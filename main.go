package main

import (
	"context"
	"fmt"
	"net/http"
	"os"

	"github.com/Masterminds/log-go"
	"github.com/crooks/jlog"
	loglevel "github.com/crooks/log-go-level"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"gitlab/sha_exporter/config"
)

const homePage = `<html>
		<head><title>SHA Exporter</title></head>
		<body>
		<h1>SHA Exporter</h1>
		<p><a href='/metrics'>Metrics</a></p>
		</body>
		</html>`

// initLogging defines the logging level and method.  If debug is true, the level
// is at least as verbose as Debug, regardless of the configured level.
func initLogging(cfg *config.Config, debug bool) error {
	loglev, err := loglevel.ParseLevel(cfg.Logging.LevelStr)
	if err != nil {
		return err
	}
	if debug {
		loglev = min(loglev, log.DebugLevel)
	}
	if cfg.Logging.Journal && jlog.Enabled() {
		log.Current = jlog.NewJournal(loglev)
	} else {
		log.Current = log.StdLogger{Level: loglev}
	}
	return nil
}

func newHandler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.Handler())
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte(homePage)); err != nil {
			log.Warnf("Error on returning home page: %s", err)
		}
	})
	return mux
}

func main() {
	flags := config.ParseFlags()
	cfg, err := config.ParseConfig(flags.Config)
	if err != nil {
		log.Fatalf("Unable to parse config file: %v", err)
	}
	if err := initLogging(cfg, flags.Debug); err != nil {
		log.Fatalf("unable to set log level: %v", err)
	}

	ctx := context.Background()
	prom := initCollectors(prometheus.DefaultRegisterer, cfg.API.URL != "")
	e := newExporter(cfg, prom)

	// flags.Hashes being set will print the group hashes and exit.
	if flags.Hashes {
		if err := e.debugGroups(ctx, os.Stdout); err != nil {
			log.Fatal(err)
		}
		return
	}

	go e.run(ctx)
	listen := fmt.Sprintf("%s:%d", cfg.Exporter.Address, cfg.Exporter.Port)
	if err := http.ListenAndServe(listen, newHandler()); err != nil {
		log.Fatalf("HTTP listener failed: %v", err)
	}
}
