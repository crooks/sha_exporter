package main

import (
	"fmt"

	"github.com/prometheus/client_golang/prometheus"
)

const (
	prefix string = "sha"
)

type prometheusMetrics struct {
	groupSHA   *prometheus.GaugeVec
	groupUsers *prometheus.GaugeVec
	fileRead   *prometheus.GaugeVec
	fileSHA    *prometheus.GaugeVec
	// The API metrics are only registered when an API is configured.
	apiUp          prometheus.Gauge
	apiLastSuccess prometheus.Gauge
}

func addPrefix(s string) string {
	return fmt.Sprintf("%s_%s", prefix, s)
}

func bool2Float(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// initCollectors creates the metrics and registers them with reg.
func initCollectors(reg prometheus.Registerer, withAPI bool) *prometheusMetrics {
	defaultGroupLabels := []string{"group", "gid"}
	sha := new(prometheusMetrics)

	sha.groupSHA = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: addPrefix("group_users_conforms"),
			Help: "Does the SHA256 hash of the users field match any of its configured hashes.",
		},
		defaultGroupLabels,
	)

	sha.groupUsers = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: addPrefix("group_users_count"),
			Help: "Number of users in the specified group.",
		},
		defaultGroupLabels,
	)

	sha.fileRead = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: addPrefix("file_read"),
			Help: "Has the exporter successfully read the file? (1=True, 0=False)",
		},
		[]string{"name"},
	)

	sha.fileSHA = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: addPrefix("file_conforms"),
			Help: "Does the SHA256 of a file match any of its configured hashes.",
		},
		[]string{"name"},
	)

	sha.apiUp = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: addPrefix("api_up"),
			Help: "Did the last attempt to fetch hashes from the API succeed? (1=True, 0=False)",
		},
	)

	sha.apiLastSuccess = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: addPrefix("api_last_success_timestamp_seconds"),
			Help: "Unix time of the last successful fetch of hashes from the API.",
		},
	)

	reg.MustRegister(sha.groupSHA, sha.groupUsers, sha.fileRead, sha.fileSHA)
	if withAPI {
		reg.MustRegister(sha.apiUp, sha.apiLastSuccess)
	}
	return sha
}

// deleteGroup removes all the series for a group that's no longer checked.
func (p *prometheusMetrics) deleteGroup(name string) {
	labels := prometheus.Labels{"group": name}
	p.groupSHA.DeletePartialMatch(labels)
	p.groupUsers.DeletePartialMatch(labels)
}

// deleteFile removes all the series for a file that's no longer checked.
func (p *prometheusMetrics) deleteFile(name string) {
	p.fileRead.DeleteLabelValues(name)
	p.fileSHA.DeleteLabelValues(name)
}
