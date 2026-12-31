package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Masterminds/log-go"
	"github.com/prometheus/client_golang/prometheus"

	"gitlab/sha_exporter/config"
)

const (
	// sha256("user1,user2,user3")
	usersSHA = "6b1567cecb30391d3e64d4698edc18c91cab43a088e3823803a5864b49fafada"
	// sha256("foo")
	fooSHA = "2c26b46b68ffc68ff99b453c1d30413413422d706483bfa0f98a5e886266e7ae"
)

func writeFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// gather returns gauge values keyed by metric name and the "group" or "name" label.
func gather(t *testing.T, reg *prometheus.Registry) map[string]float64 {
	t.Helper()
	families, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := make(map[string]float64)
	for _, family := range families {
		for _, m := range family.GetMetric() {
			key := family.GetName()
			for _, label := range m.GetLabel() {
				if label.GetName() != "gid" {
					key += "/" + label.GetValue()
				}
			}
			got[key] = m.GetGauge().GetValue()
		}
	}
	return got
}

func TestCollectWithAPI(t *testing.T) {
	foo := writeFile(t, "foo", "foo")
	status := http.StatusOK
	body := `{"groups": {"group1": {"hash": "` + strings.ToUpper(usersSHA) + `"}, "group2": {"hash": "` + fooSHA + `"}},
		"files": {"remote": {"path": "` + foo + `", "hash": "` + fooSHA + `"},
		          "both": {"path": "` + foo + `", "hash": "` + usersSHA + `"}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer sekrit" {
			t.Errorf("Unexpected Authorization header: %q", got)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	cfg := &config.Config{
		GroupFile: writeFile(t, "group", "group1:x:4:user2,user3,user1\ngroup2:x:5:user1\nother:x:6:user1\n"),
		// This overrides the (mismatching) hash provided by the API
		Files: map[string]config.FileMetric{"both": {Path: foo, Hash: fooSHA}},
		API:   config.API{URL: srv.URL, TokenFile: writeFile(t, "token", "sekrit\n"), Timeout: 5},
	}
	reg := prometheus.NewRegistry()
	e := newExporter(cfg, initCollectors(reg, true))

	check := func(step string, want map[string]float64) {
		t.Helper()
		if err := e.collect(context.Background()); err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		got := gather(t, reg)
		if got["sha_api_last_success_timestamp_seconds"] == 0 {
			t.Errorf("%s: last success timestamp isn't set", step)
		}
		delete(got, "sha_api_last_success_timestamp_seconds")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: Unexpected metrics.\nExpected=%v\nGot=%v", step, want, got)
		}
	}

	want := map[string]float64{
		"sha_api_up":                      1,
		"sha_group_users_conforms/group1": 1,
		"sha_group_users_conforms/group2": 0,
		"sha_group_users_count/group1":    3,
		"sha_group_users_count/group2":    1,
		"sha_file_read/remote":            1,
		"sha_file_read/both":              1,
		"sha_file_conforms/remote":        1,
		"sha_file_conforms/both":          1,
	}
	check("fetched", want)

	// The last good hashes remain in use when the API fails
	status = http.StatusInternalServerError
	want["sha_api_up"] = 0
	check("api failed", want)

	// Entries withdrawn from the API are removed, but local ones persist
	status = http.StatusOK
	body = `{"groups": {}, "files": {}}`
	check("withdrawn", map[string]float64{
		"sha_api_up":             1,
		"sha_file_read/both":     1,
		"sha_file_conforms/both": 1,
	})
}

func TestFetchRejectsInvalid(t *testing.T) {
	tests := map[string]string{
		"not json":      `<html></html>`,
		"unrelated":     `{"error": "nope"}`,
		"short hash":    `{"groups": {"wheel": {"hash": "abcd"}}}`,
		"non-hex hash":  `{"groups": {"wheel": {"hash": "` + strings.Repeat("z", 64) + `"}}}`,
		"no group hash": `{"groups": {"wheel": {"hashes": []}}}`,
		"bad in group":  `{"groups": {"wheel": {"hashes": ["` + fooSHA + `", ""]}}}`,
		"no file hash":  `{"files": {"foo": {"path": "/etc/foo", "hashes": []}}}`,
		"bad in hashes": `{"files": {"foo": {"path": "/etc/foo", "hash": "` + fooSHA + `", "hashes": ["abcd"]}}}`,
		"relative path": `{"files": {"foo": {"path": "etc/foo", "hash": "` + fooSHA + `"}}}`,
		"too large":     `{"groups": {}}` + strings.Repeat(" ", maxAPIResponse),
	}
	for name, body := range tests {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			defer srv.Close()
			if _, err := newAPIClient(config.API{URL: srv.URL, Timeout: 5}).fetch(context.Background()); err == nil {
				t.Error("Expected an error")
			}
		})
	}
}

func TestReadGroupsMalformed(t *testing.T) {
	path := writeFile(t, "group", "broken:x\n\ngood:x:1:user1\r\n")
	groups, err := readGroups(path, map[string]config.GroupMetric{"broken": {}, "good": {}})
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].name != "good" || groups[0].users != "user1" {
		t.Errorf("Unexpected groups: %+v", groups)
	}
}

func TestCountUsersEmpty(t *testing.T) {
	group := initGroup(strings.Split("empty:x:5:", ":"))
	if got := group.countUsers(); got != 0 {
		t.Errorf("Unexpected user count. Expected=0, Got=%f", got)
	}
}

func TestUnreadableFile(t *testing.T) {
	foo := writeFile(t, "foo", "foo")
	reg := prometheus.NewRegistry()
	e := newExporter(&config.Config{
		GroupFile: writeFile(t, "group", ""),
		Files:     map[string]config.FileMetric{"foo": {Path: foo, Hash: fooSHA}},
	}, initCollectors(reg, false))
	check := func(want map[string]float64) {
		t.Helper()
		if err := e.collect(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := gather(t, reg); !reflect.DeepEqual(got, want) {
			t.Errorf("Unexpected metrics. Expected=%v, Got=%v", want, got)
		}
	}
	check(map[string]float64{"sha_file_read/foo": 1, "sha_file_conforms/foo": 1})
	if err := os.Remove(foo); err != nil {
		t.Fatal(err)
	}
	check(map[string]float64{"sha_file_read/foo": 0})
}

func TestInitLoggingDebug(t *testing.T) {
	original := log.Current
	defer func() { log.Current = original }()
	tests := []struct {
		level string
		debug bool
		want  int
	}{
		{"info", false, log.InfoLevel},
		{"info", true, log.DebugLevel},
		{"trace", true, log.TraceLevel},
	}
	for _, tt := range tests {
		cfg := new(config.Config)
		cfg.Logging.LevelStr = tt.level
		if err := initLogging(cfg, tt.debug); err != nil {
			t.Fatal(err)
		}
		if got := log.Current.(log.StdLogger).Level; got != tt.want {
			t.Errorf("level=%s debug=%t: Expected=%d, Got=%d", tt.level, tt.debug, tt.want, got)
		}
	}
}

func TestGroupHash(t *testing.T) {
	path := writeFile(t, "group", "group1:x:4:user2,user3,user1\ngroup2:x:5:\n")
	got, err := groupHash(path, "group1")
	if err != nil {
		t.Fatal(err)
	}
	if got != usersSHA {
		t.Errorf("Unexpected group hash: Expected=%s, Got=%s", usersSHA, got)
	}
	if _, err := groupHash(path, "missing"); err == nil {
		t.Error("Expected an error for a group that doesn't exist")
	}
}

func TestMultipleFileHashes(t *testing.T) {
	foo := writeFile(t, "foo", "foo")
	body := `{"files": {
		"first":  {"path": "` + foo + `", "hashes": ["` + fooSHA + `", "` + usersSHA + `"]},
		"last":   {"path": "` + foo + `", "hashes": ["` + usersSHA + `", "` + strings.ToUpper(fooSHA) + `"]},
		"hash":   {"path": "` + foo + `", "hash": "` + fooSHA + `", "hashes": ["` + usersSHA + `"]},
		"hashes": {"path": "` + foo + `", "hash": "` + usersSHA + `", "hashes": ["` + fooSHA + `"]},
		"none":   {"path": "` + foo + `", "hashes": ["` + usersSHA + `"]}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	cfgFile := writeFile(t, "cfg.yml", `
groupfile: `+writeFile(t, "group", "")+`
api: {url: "`+srv.URL+`"}
files:
  local:
    path: `+foo+`
    hashes:
      - `+usersSHA+`
      - `+fooSHA+`
`)
	cfg, err := config.ParseConfig(cfgFile)
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	if err := newExporter(cfg, initCollectors(reg, true)).collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := gather(t, reg)
	for name, want := range map[string]float64{"first": 1, "last": 1, "hash": 1, "hashes": 1, "none": 0, "local": 1} {
		if v, ok := got["sha_file_conforms/"+name]; !ok || v != want {
			t.Errorf("%s: Expected=%v, Got=%v (exported=%t)", name, want, v, ok)
		}
	}
}

func TestMultipleGroupHashes(t *testing.T) {
	body := `{"groups": {
		"first":  {"hashes": ["` + usersSHA + `", "` + fooSHA + `"]},
		"last":   {"hashes": ["` + fooSHA + `", "` + strings.ToUpper(usersSHA) + `"]},
		"hash":   {"hash": "` + usersSHA + `", "hashes": ["` + fooSHA + `"]},
		"hashes": {"hash": "` + fooSHA + `", "hashes": ["` + usersSHA + `"]},
		"none":   {"hashes": ["` + fooSHA + `"]}}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()

	want := map[string]float64{"first": 1, "last": 1, "hash": 1, "hashes": 1, "none": 0, "local": 1}
	var groupFile strings.Builder
	for name := range want {
		groupFile.WriteString(name)
		groupFile.WriteString(":x:4:user2,user3,user1\n")
	}
	cfg, err := config.ParseConfig(writeFile(t, "cfg.yml", `
groupfile: `+writeFile(t, "group", groupFile.String())+`
api: {url: "`+srv.URL+`"}
groups:
  local:
    hashes:
      - `+fooSHA+`
      - `+usersSHA+`
`))
	if err != nil {
		t.Fatal(err)
	}
	reg := prometheus.NewRegistry()
	if err := newExporter(cfg, initCollectors(reg, true)).collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := gather(t, reg)
	for name, want := range want {
		if v, ok := got["sha_group_users_conforms/"+name]; !ok || v != want {
			t.Errorf("%s: Expected=%v, Got=%v (exported=%t)", name, want, v, ok)
		}
	}
}
