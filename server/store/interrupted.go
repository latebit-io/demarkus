package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/latebit-io/demarkus/protocol"
	"github.com/latebit-io/demarkus/protocol/storefmt"
)

const abandonedAfter = time.Minute

// ErrSetAside means a damaged version was moved away.
var ErrSetAside = errors.New("damaged version set aside")

// FinishInterrupted makes a crashed write current; nil without one.
func (s *Store) FinishInterrupted(reqPath string) (*storefmt.Document, error) {
	loc, err := s.locate(reqPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	release, err := s.lock()
	if err != nil {
		return nil, err
	}
	defer release()
	doc, err := s.finishLocked(&loc)
	if doc != nil && !doc.Archived {
		s.UpdateIndex(reqPath, doc.Content, doc.Version)
	}
	return doc, err
}

func (s *Store) finishLocked(loc *docLocation) (*storefmt.Document, error) {
	version, err := loc.interruptedVersion()
	if err != nil || version == 0 || !s.spelledOnDisk(loc.versionReqPath(version)) {
		return nil, err
	}
	if _, err := s.contain(loc.docDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return loc.finish(version)
}

func (s *Store) finishWalked(reqPath, resolved string, highest int, report func(string, int, error)) (string, error) {
	if report == nil || versionNumber(filepath.Base(resolved)) == highest {
		return resolved, nil
	}
	loc, err := s.locate(reqPath)
	if err != nil {
		return "", err
	}
	release, err := s.lock()
	if err != nil {
		report(reqPath, highest, err)
		return resolved, nil
	}
	defer release()
	doc, err := s.finishLocked(&loc)
	if doc != nil {
		resolved = loc.versionFile(doc.Version)
	}
	if doc != nil || err != nil {
		report(reqPath, highest, err)
	}
	return resolved, nil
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

func (loc *docLocation) finish(version int) (*storefmt.Document, error) {
	doc, err := loc.verified(version)
	if errors.Is(err, storefmt.ErrIntegrity) {
		err = errors.Join(err, loc.setAside(version))
	}
	if err != nil {
		return nil, fmt.Errorf("interrupted version %d of /%s: %w", version, loc.rel, err)
	}
	if err := syncStored(loc.versionFile(version)); err != nil {
		return nil, err
	}
	unsynced := swapCurrent(loc.current, newVersionSymlinkTarget(loc.base, version))
	if !storefmt.Committed(unsynced) {
		return nil, unsynced
	}
	return doc, unsynced
}

func (loc *docLocation) verified(version int) (*storefmt.Document, error) {
	data, modified, err := readStored(loc.versionFile(version))
	if err != nil {
		return nil, err
	}
	if err := verifyFormat(data, "/"+loc.rel, version); err != nil {
		return nil, err
	}
	previous, _, err := readStored(loc.versionFile(version - 1))
	if err == nil {
		err = verifyLink(previous, data, version)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	archived, err := effectiveArchived(loc.docDir, data)
	if err != nil {
		return nil, err
	}
	return documentFromStored(data, modified, version, archived), nil
}

func readStored(file string) ([]byte, time.Time, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return nil, time.Time{}, err
	}
	if !info.Mode().IsRegular() {
		return nil, time.Time{}, fmt.Errorf("%w: %s is not a regular file", storefmt.ErrIntegrity, filepath.Base(file))
	}
	if info.Size() > int64(protocol.MaxBodyLength+storefmt.MaxStoreFrontmatter) {
		return nil, time.Time{}, fmt.Errorf("%w: %s: %w", storefmt.ErrIntegrity, filepath.Base(file), storefmt.ErrSizeLimit)
	}
	data, err := os.ReadFile(file)
	return data, info.ModTime(), err
}

func (loc *docLocation) setAside(version int) error {
	file := loc.versionFile(version)
	info, err := os.Lstat(file)
	if err != nil || time.Since(info.ModTime()) < abandonedAfter {
		return err
	}
	aside := fmt.Sprintf(".damaged-v%d-%d", version, info.ModTime().UnixNano())
	if err := os.Rename(file, filepath.Join(loc.docDir, aside)); err != nil {
		return err
	}
	return fmt.Errorf("%w as %s", ErrSetAside, aside)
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
