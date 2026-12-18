package history

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/render"
	"github.com/latebit-io/demarkus/protocol/storefmt"
)

// Revision identifies a stored write.
type Revision struct {
	Version  int       `json:"version"`
	Modified time.Time `json:"modified"`
}

// Stamp reads a fetched revision's stored identity.
func Stamp(resp protocol.Response) (Revision, error) {
	n, err := strconv.Atoi(resp.Metadata["version"])
	if err != nil || n < 1 {
		return Revision{}, errors.New("missing or invalid document version")
	}
	at, err := time.Parse(time.RFC3339, resp.Metadata["modified"])
	if err != nil {
		return Revision{}, fmt.Errorf("invalid modification time: %w", err)
	}
	return Revision{n, at}, nil
}

// Parse returns retained versions newest first without assuming continuity.
func Parse(path string, resp protocol.Response) ([]Revision, error) {
	if resp.Status != protocol.StatusOK {
		return nil, fmt.Errorf("versions of %s: %s", path, resp.Status)
	}
	if resp.Metadata["chain-valid"] != "true" {
		return nil, fmt.Errorf("unverified version chain for %s", path)
	}
	total, err := strconv.Atoi(resp.Metadata["total"])
	if err != nil || total < 1 || total > len(resp.Body) {
		return nil, errors.New("invalid version count")
	}
	current, err := strconv.Atoi(resp.Metadata["current"])
	if err != nil || current < total {
		return nil, errors.New("invalid current version")
	}
	if storefmt.ContainsDotDot(path) || protocol.ValidateRequestPath(path) != nil {
		return nil, errors.New("invalid version request path")
	}
	path = storefmt.CanonicalPath(path)
	body, ok := strings.CutPrefix(resp.Body, render.VersionsHeading(path))
	if !ok {
		return nil, fmt.Errorf("unexpected version history for %s", path)
	}
	var versions []Revision
	for line := range strings.Lines(body) {
		row, ok := strings.CutPrefix(line, "- [v")
		if !ok {
			return nil, errors.New("invalid version row")
		}
		number, _, ok := strings.Cut(row, "]")
		version, err := strconv.Atoi(number)
		if !ok || err != nil || version <= 0 || (len(versions) == 0 && version != current) ||
			(len(versions) > 0 && version >= versions[len(versions)-1].Version) {
			return nil, errors.New("invalid version ordering")
		}
		_, stamp, _ := strings.CutLast(strings.TrimSuffix(row, "\n"), " - ")
		at, err := time.Parse(time.RFC3339, stamp)
		if err != nil || render.VersionLine(path, version, at) != line {
			return nil, fmt.Errorf("invalid v%d entry for %s", version, path)
		}
		versions = append(versions, Revision{version, at})
	}
	if len(versions) != total {
		return nil, fmt.Errorf("expected %d versions, received %d", total, len(versions))
	}
	return versions, nil
}
