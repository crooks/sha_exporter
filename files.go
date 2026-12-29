package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
)

// fileHash returns the hex encoded SHA-256 of a file's content.
func fileHash(fileName string) (string, error) {
	f, err := os.Open(fileName)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
