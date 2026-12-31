package config

import (
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"slices"

	"gopkg.in/yaml.v3"
)

// Flags are the command line Flags
type Flags struct {
	Config string
	Debug  bool
	Hashes bool
	// File is the path of a single file to hash.
	File string
	// Group is the name of a single group to hash.
	Group string
}

// GroupMetric is the expected state of a group.  Each hash is the hex encoded
// SHA-256 of its sorted, comma separated, members.  The group conforms if it
// matches Hash or any of Hashes.
type GroupMetric struct {
	Hash   string   `yaml:"hash" json:"hash"`
	Hashes []string `yaml:"hashes" json:"hashes"`
}

// Matches returns true if hash is one of the group's expected hashes.
func (g GroupMetric) Matches(hash string) bool {
	return hash == g.Hash || slices.Contains(g.Hashes, hash)
}

// FileMetric is the expected state of a file.  The file conforms if it matches
// Hash or any of Hashes.
type FileMetric struct {
	Path   string   `yaml:"path" json:"path"`
	Hash   string   `yaml:"hash" json:"hash"`
	Hashes []string `yaml:"hashes" json:"hashes"`
}

// Matches returns true if hash is one of the file's expected hashes.
func (f FileMetric) Matches(hash string) bool {
	return hash == f.Hash || slices.Contains(f.Hashes, hash)
}

// API defines an optional central source of file and group hashes.
type API struct {
	// URL returns the hashes as JSON.  If it's empty, only local hashes are used.
	URL string `yaml:"url"`
	// TokenFile is an optional file containing a bearer token.
	TokenFile string `yaml:"token_file"`
	// Timeout for each request, in seconds.
	Timeout int `yaml:"timeout"`
}

// Config contains all the configuration settings
type Config struct {
	// Groups is keyed by groupname and contains the sha256 has (in hex, formatted as a string)
	Groups         map[string]GroupMetric `yaml:"groups"`
	GroupFile      string                 `yaml:"groupfile"`
	Files          map[string]FileMetric  `yaml:"files"`
	ScrapeInterval int                    `yaml:"scrape_interval"`
	API            API                    `yaml:"api"`
	Exporter       struct {
		Address string `yaml:"address"`
		Port    int    `yaml:"port"`
	}
	Logging struct {
		Journal  bool   `yaml:"journal"`
		LevelStr string `yaml:"level"`
	} `yaml:"logging"`
}

// ParseConfig imports a yaml formatted config file into a Config struct
func ParseConfig(filename string) (*Config, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	config := &Config{}
	d := yaml.NewDecoder(file)
	if err := d.Decode(&config); err != nil {
		return nil, err
	}
	// Define some defaults
	if config.GroupFile == "" {
		config.GroupFile = "/etc/group"
	}
	if config.ScrapeInterval == 0 {
		config.ScrapeInterval = 60
	}
	if config.Exporter.Address == "" {
		config.Exporter.Address = "0.0.0.0"
	}
	if config.Exporter.Port == 0 {
		config.Exporter.Port = 9773
	}
	if config.Logging.LevelStr == "" {
		config.Logging.LevelStr = "info"
	}
	if config.API.Timeout == 0 {
		config.API.Timeout = 10
	}
	if err := config.API.validate(); err != nil {
		return nil, fmt.Errorf("invalid api config: %w", err)
	}
	return config, nil
}

func (a API) validate() error {
	if a.Timeout < 0 {
		return errors.New("timeout must not be negative")
	}
	if a.URL == "" {
		return nil
	}
	u, err := url.Parse(a.URL)
	if err != nil {
		return err
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("%q is not an http or https URL", a.URL)
	}
	return nil
}

// nonEmpty returns a flag parser that stores a string in dst.  Empty values are
// rejected, as they'd otherwise be indistinguishable from the flag not being set.
func nonEmpty(dst *string) func(string) error {
	return func(s string) error {
		if s == "" {
			return errors.New("value must not be empty")
		}
		*dst = s
		return nil
	}
}

// ParseFlags processes arguments passed on the command line in the format
// standard format: --foo=bar
func ParseFlags() *Flags {
	f := new(Flags)
	flag.StringVar(&f.Config, "config", "examples/sha_exporter.yml", "Path to sha_exporter configuration file")
	flag.BoolVar(&f.Debug, "debug", false, "Log at Debug level, overriding a less verbose level in the config file")
	flag.BoolVar(&f.Hashes, "hashes", false, "Print hash details for each group and then exit")
	flag.Func("file", "Print the hash of the file at this `path` and then exit", nonEmpty(&f.File))
	flag.Func("group", "Print the hash of the members of the group with this `name` and then exit", nonEmpty(&f.Group))
	flag.Parse()
	return f
}
