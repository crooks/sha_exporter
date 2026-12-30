package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/Masterminds/log-go"

	"gitlab/sha_exporter/config"
)

// groupFieldCount is the number of colon separated fields in an /etc/group entry.
const groupFieldCount = 4

type etcGroupEntry struct {
	name  string
	gid   string
	users string
}

// readGroups returns the entries in groupFileName that are named in wanted, in
// the order they appear in the file.
func readGroups(groupFileName string, wanted map[string]config.GroupMetric) ([]*etcGroupEntry, error) {
	content, err := os.ReadFile(groupFileName)
	if err != nil {
		return nil, err
	}
	var groups []*etcGroupEntry
	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Split(strings.TrimSuffix(line, "\r"), ":")
		if _, ok := wanted[fields[0]]; !ok {
			log.Tracef("Unwanted group \"%s\".  Continuing", fields[0])
			continue
		}
		if len(fields) < groupFieldCount {
			log.Warnf("Ignoring malformed entry for group %s in %s", fields[0], groupFileName)
			continue
		}
		groups = append(groups, initGroup(fields))
	}
	return groups, nil
}

// groupHash returns the hash of the members of a single group in groupFileName.
func groupHash(groupFileName, name string) (string, error) {
	groups, err := readGroups(groupFileName, map[string]config.GroupMetric{name: {}})
	if err != nil {
		return "", err
	}
	if len(groups) == 0 {
		return "", fmt.Errorf("group %q not found in %s", name, groupFileName)
	}
	return groups[0].usersHash(), nil
}

// initGroup creates an entry from the (at least groupFieldCount) fields of a group file line.
func initGroup(groupFields []string) *etcGroupEntry {
	return &etcGroupEntry{
		name:  groupFields[0],
		gid:   groupFields[2],
		users: groupFields[3],
	}
}

// debug writes the sorted users string and the associated hash
func (group *etcGroupEntry) debug(w io.Writer) {
	fmt.Fprintf(w, "%s:-\n", group.name)
	fmt.Fprintf(w, "  %s\n", group.sortUsers())
	fmt.Fprintf(w, "  %s\n", group.usersHash())
}

// sortUsers takes a users string E.g. "user3,user1,user2" and returns "user1,user2,user3"
func (group *etcGroupEntry) sortUsers() string {
	users := strings.Split(group.users, ",")
	slices.Sort(users)
	return strings.Join(users, ",")
}

func (group *etcGroupEntry) countUsers() float64 {
	// Splitting an empty string returns a single, empty, element.
	if group.users == "" {
		return 0
	}
	users := strings.Split(group.users, ",")
	return float64(len(users))
}

// usersHash returns the hex encoded SHA-256 of the sorted users string.
func (group *etcGroupEntry) usersHash() string {
	h := sha256.Sum256([]byte(group.sortUsers()))
	return hex.EncodeToString(h[:])
}
