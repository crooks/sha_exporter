package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gitlab/sha_exporter/config"
)

// maxAPIResponse is the largest response body, in bytes, accepted from the API.
const maxAPIResponse = 10 << 20

// hashSet is a collection of expected hashes, keyed by group name and by the
// name given to a file.  It's also the format of the API's JSON response.
type hashSet struct {
	Groups map[string]config.GroupMetric `json:"groups"`
	Files  map[string]config.FileMetric  `json:"files"`
}

// merge returns a new hashSet with the content of both sets.  Where a name
// exists in both, the entry in override is used.
func (h hashSet) merge(override hashSet) hashSet {
	merged := hashSet{
		Groups: make(map[string]config.GroupMetric),
		Files:  make(map[string]config.FileMetric),
	}
	for _, set := range []hashSet{h, override} {
		for k, v := range set.Groups {
			merged.Groups[k] = v
		}
		for k, v := range set.Files {
			merged.Files[k] = v
		}
	}
	return merged
}

// normalize validates every entry and converts hashes to lower case.
func (h hashSet) normalize() error {
	// This distinguishes a genuinely empty set from unrelated JSON, such as an
	// error message, which would otherwise silently disable all the checks.
	if h.Groups == nil && h.Files == nil {
		return errors.New("neither groups nor files are defined")
	}
	for name, group := range h.Groups {
		if err := normalizeHashes(&group.Hash, group.Hashes); err != nil {
			return fmt.Errorf("group %q: %w", name, err)
		}
		h.Groups[name] = group
	}
	for name, file := range h.Files {
		if !filepath.IsAbs(file.Path) {
			return fmt.Errorf("file %q: path %q is not absolute", name, file.Path)
		}
		if err := normalizeHashes(&file.Hash, file.Hashes); err != nil {
			return fmt.Errorf("file %q: %w", name, err)
		}
		h.Files[name] = file
	}
	return nil
}

// normalizeHashes normalizes, in place, the hash and hashes of a single entry.
// Either can be empty, but not both.
func normalizeHashes(hash *string, hashes []string) error {
	if *hash == "" && len(hashes) == 0 {
		return errors.New("neither hash nor hashes are defined")
	}
	if *hash != "" {
		normalized, err := normalizeHash(*hash)
		if err != nil {
			return err
		}
		*hash = normalized
	}
	for i := range hashes {
		normalized, err := normalizeHash(hashes[i])
		if err != nil {
			return fmt.Errorf("hashes[%d]: %w", i, err)
		}
		hashes[i] = normalized
	}
	return nil
}

func normalizeHash(hash string) (string, error) {
	b, err := hex.DecodeString(hash)
	if err != nil || len(b) != sha256.Size {
		return "", fmt.Errorf("%q is not a hex encoded SHA-256 hash", hash)
	}
	return strings.ToLower(hash), nil
}

// apiClient fetches expected hashes from a central API.
type apiClient struct {
	url       string
	tokenFile string
	client    *http.Client
}

func newAPIClient(cfg config.API) *apiClient {
	return &apiClient{
		url:       cfg.URL,
		tokenFile: cfg.TokenFile,
		client:    &http.Client{Timeout: time.Duration(cfg.Timeout) * time.Second},
	}
}

// fetch returns the API's current hashes.  A response containing any invalid
// entry is rejected in its entirety.
func (a *apiClient) fetch(ctx context.Context) (hashSet, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return hashSet{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "sha_exporter")
	if a.tokenFile != "" {
		// Read on every request so that tokens can be rotated without a restart.
		token, err := os.ReadFile(a.tokenFile)
		if err != nil {
			return hashSet{}, fmt.Errorf("unable to read API token: %w", err)
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return hashSet{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return hashSet{}, fmt.Errorf("unexpected API response: %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponse+1))
	if err != nil {
		return hashSet{}, fmt.Errorf("unable to read API response: %w", err)
	}
	if len(body) > maxAPIResponse {
		return hashSet{}, fmt.Errorf("API response exceeds %d bytes", maxAPIResponse)
	}
	var hashes hashSet
	if err := json.Unmarshal(body, &hashes); err != nil {
		return hashSet{}, fmt.Errorf("unable to parse API response: %w", err)
	}
	if err := hashes.normalize(); err != nil {
		return hashSet{}, fmt.Errorf("invalid API response: %w", err)
	}
	return hashes, nil
}
