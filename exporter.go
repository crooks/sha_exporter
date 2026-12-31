package main

import (
	"context"
	"io"
	"time"

	"github.com/Masterminds/log-go"

	"gitlab/sha_exporter/config"
)

// exporter compares files and groups with their expected hashes.
type exporter struct {
	groupFile string
	interval  time.Duration
	prom      *prometheusMetrics
	// api is nil when no central API is configured.
	api *apiClient
	// local hashes come from the config file, remote are the last good ones from the API.
	local  hashSet
	remote hashSet
	// checked is the set of hashes used by the most recent collection.
	checked hashSet
}

func newExporter(cfg *config.Config, prom *prometheusMetrics) *exporter {
	e := &exporter{
		groupFile: cfg.GroupFile,
		interval:  time.Duration(cfg.ScrapeInterval) * time.Second,
		prom:      prom,
		local:     hashSet{Groups: cfg.Groups, Files: cfg.Files},
	}
	if cfg.API.URL != "" {
		e.api = newAPIClient(cfg.API)
	}
	return e
}

// run collects metrics, at each interval, forever.
func (e *exporter) run(ctx context.Context) {
	log.Infof("Parsing group file %s at interval %s", e.groupFile, e.interval)
	for {
		if err := e.collect(ctx); err != nil {
			log.Fatal(err)
		}
		time.Sleep(e.interval)
	}
}

// collect performs a single check of all the groups and files.
func (e *exporter) collect(ctx context.Context) error {
	expected := e.expectedHashes(ctx)
	e.removeStale(expected)
	e.checked = expected
	if err := e.checkGroups(expected.Groups); err != nil {
		return err
	}
	e.checkFiles(expected.Files)
	return nil
}

// expectedHashes returns the hashes from the API, overridden by those in the
// config file.  If the API is unavailable, its last good response is used.
func (e *exporter) expectedHashes(ctx context.Context) hashSet {
	if e.api != nil {
		remote, err := e.api.fetch(ctx)
		if err != nil {
			log.Warnf("Unable to refresh hashes from the API: %v", err)
		} else {
			log.Debugf("Fetched hashes from the API: Groups=%d, Files=%d", len(remote.Groups), len(remote.Files))
			e.remote = remote
			e.prom.apiLastSuccess.SetToCurrentTime()
		}
		e.prom.apiUp.Set(bool2Float(err == nil))
	}
	return e.remote.merge(e.local)
}

// removeStale deletes the metrics of anything that was checked by the previous
// collection but is no longer expected.
func (e *exporter) removeStale(expected hashSet) {
	for name := range e.checked.Groups {
		if _, ok := expected.Groups[name]; !ok {
			e.prom.deleteGroup(name)
		}
	}
	for name := range e.checked.Files {
		if _, ok := expected.Files[name]; !ok {
			e.prom.deleteFile(name)
		}
	}
}

func (e *exporter) checkGroups(expected map[string]config.GroupMetric) error {
	groups, err := readGroups(e.groupFile, expected)
	if err != nil {
		return err
	}
	var success, fail int
	for _, group := range groups {
		want, got := expected[group.name], group.usersHash()
		conforms := want.Matches(got)
		if conforms {
			log.Tracef("Hash collision for %s: %s", group.name, got)
			success++
		} else {
			log.Debugf("No hash collision for %s: Expected=%+v, Got=%s", group.name, want, got)
			fail++
		}
		e.prom.groupSHA.WithLabelValues(group.name, group.gid).Set(bool2Float(conforms))
		e.prom.groupUsers.WithLabelValues(group.name, group.gid).Set(group.countUsers())
	}
	log.Debugf("Processed %d group entries: Success=%d, Fail=%d", len(groups), success, fail)
	return nil
}

func (e *exporter) checkFiles(expected map[string]config.FileMetric) {
	var success, fail, missing int
	for name, file := range expected {
		got, err := fileHash(file.Path)
		e.prom.fileRead.WithLabelValues(name).Set(bool2Float(err == nil))
		if err != nil {
			log.Warnf("Hashing of %s failed with: %v", name, err)
			// Conformity is unknown, so don't keep exporting the previous result.
			e.prom.fileSHA.DeleteLabelValues(name)
			missing++
			continue
		}
		conforms := file.Matches(got)
		log.Debugf("Processing file %s with path %s. Hash=%s, Collision=%t", name, file.Path, got, conforms)
		e.prom.fileSHA.WithLabelValues(name).Set(bool2Float(conforms))
		if conforms {
			success++
		} else {
			fail++
		}
	}
	log.Debugf("Processed %d files: Success=%d, Fail=%d, NotFound=%d", len(expected), success, fail, missing)
}

// debugGroups writes the sorted members, and their hash, of each expected group.
func (e *exporter) debugGroups(ctx context.Context, w io.Writer) error {
	groups, err := readGroups(e.groupFile, e.expectedHashes(ctx).Groups)
	if err != nil {
		return err
	}
	for _, group := range groups {
		group.debug(w)
	}
	return nil
}
