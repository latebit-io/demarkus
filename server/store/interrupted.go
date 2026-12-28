package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/latebit-io/demarkus/protocol/storefmt"
)

const abandonedAfter = time.Minute

// FinishInterrupted makes a crashed write current; nil without one.
func (s *Store) FinishInterrupted(reqPath string) (*storefmt.Document, error) {
	loc, err := s.locate(reqPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	version, err := loc.interruptedVersion()
	if err != nil || version == 0 {
		return nil, err
	}
	if _, err := s.contain(loc.docDir); err != nil {
		return nil, err
	}
	unsynced := loc.finish(version)
	if !storefmt.Committed(unsynced) {
		return nil, unsynced
	}
	doc, err := s.ReadCurrent(reqPath)
	if err != nil {
		return nil, errors.Join(unsynced, err)
	}
	if !doc.Archived {
		s.UpdateIndex(reqPath, doc.Content, doc.Version)
	}
	return doc, unsynced
}

func (s *Store) finishWalked(reqPath, resolved string, highest int, report func(string, int, error)) (string, error) {
	if report == nil || versionNumber(filepath.Base(resolved)) == highest {
		return resolved, nil
	}
	loc, err := s.locate(reqPath)
	if err != nil {
		return "", err
	}
	version, err := loc.interruptedVersion()
	if err != nil || version == 0 {
		return resolved, err
	}
	err = loc.finish(version)
	report(reqPath, version, err)
	if !storefmt.Committed(err) {
		return resolved, nil
	}
	return loc.versionFile(version), nil
}

func (loc *docLocation) interruptedVersion() (int, error) {
	next := 1
	target, err := os.Readlink(loc.current)
	switch {
	case err == nil:
		next = versionNumber(filepath.Base(target)) + 1
		if target != newVersionSymlinkTarget(loc.base, next-1) {
			return 0, nil
		}
	case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ENOTDIR):
		return 0, nil
	case !errors.Is(err, os.ErrNotExist):
		return 0, err
	}
	if stored, err := loc.stored(next); err != nil || !stored {
		return 0, err
	}
	if later, err := loc.stored(next + 1); err != nil || later {
		return 0, err
	}
	return next, nil
}

func (loc *docLocation) stored(version int) (bool, error) {
	_, err := os.Lstat(loc.versionFile(version))
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	return err == nil, err
}

func (loc *docLocation) finish(version int) error {
	if err := loc.verifyVersion(version); err != nil {
		return fmt.Errorf("interrupted version %d of /%s: %w", version, loc.rel, err)
	}
	if err := syncStored(loc.versionFile(version)); err != nil {
		return err
	}
	return swapCurrent(loc.current, newVersionSymlinkTarget(loc.base, version))
}

func (loc *docLocation) verifyVersion(version int) error {
	data, err := os.ReadFile(loc.versionFile(version))
	if err != nil {
		return err
	}
	if err := verifyFormat(data, "/"+loc.rel, version); err != nil {
		return errors.Join(err, loc.setAside(version))
	}
	previous, err := os.ReadFile(loc.versionFile(version - 1))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return verifyLink(previous, data, version)
}

func (loc *docLocation) setAside(version int) error {
	file := loc.versionFile(version)
	info, err := os.Lstat(file)
	if err != nil || time.Since(info.ModTime()) < abandonedAfter {
		return err
	}
	aside := fmt.Sprintf(".damaged-v%d-%d", version, info.ModTime().UnixNano())
	return os.Rename(file, filepath.Join(filepath.Dir(file), aside))
}

func verifyFormat(data []byte, docPath string, version int) error {
	header, err := storefmt.InspectStoredVersion(data)
	if err == nil {
		err = header.CheckNames(docPath, version)
	}
	if err != nil {
		return fmt.Errorf("%w: v%d: %v", storefmt.ErrIntegrity, version, err)
	}
	return nil
}

func verifyLink(previous, data []byte, version int) error {
	recorded := storefmt.ExtractPreviousHash(data)
	if recorded == "" {
		return fmt.Errorf("%w: v%d missing previous-hash", storefmt.ErrIntegrity, version)
	}
	if expected := "sha256-" + storefmt.StoredETag(previous); recorded != expected {
		return fmt.Errorf("%w: v%d chain broken: previous-hash mismatch (want %s, got %s)",
			storefmt.ErrIntegrity, version, expected, recorded)
	}
	return nil
}

func syncStored(file string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	if err := errors.Join(syncFile(f), f.Close()); err != nil {
		return fmt.Errorf("sync %s: %w", filepath.Base(file), err)
	}
	return syncDir(filepath.Dir(file))
}
