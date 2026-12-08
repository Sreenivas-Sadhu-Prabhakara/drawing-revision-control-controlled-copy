package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/sreenivas-sadhu-prabhakara/drawing-revision-control-controlled-copy/internal/drawings"
)

// maxFileBytes caps one uploaded drawing. A multi-sheet PDF or a STEP model of
// a machined part is well inside it.
const maxFileBytes = 64 << 20 // 64 MiB

// Store keeps the register in memory and on disk in one plain JSON file, and
// the uploaded drawing files in a folder beside it named after their SHA-256.
//
// Writes go to a temporary file in the same directory and are then renamed
// over the old one, so a crash, a full disk or a closed laptop leaves the
// previous good file intact rather than half of a new one.
type Store struct {
	mu       sync.RWMutex
	path     string
	files    string
	register *drawings.Register
}

// OpenStore loads the data file, or starts an empty register if there is not
// one yet. It does not create anything until something is saved, so running
// the tool to look at it leaves nothing behind.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute, files: strings.TrimSuffix(absolute, ".json") + "-files", register: drawings.New()}

	raw, err := os.ReadFile(absolute)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	}
	if len(raw) == 0 {
		return s, nil
	}
	loaded := drawings.New()
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is not valid JSON: %w", absolute, err)
	}
	loaded.Normalise()
	s.register = loaded
	return s, nil
}

// Path is where the data file lives, printed at startup and shown in the
// interface so the owner always knows which file they are editing.
func (s *Store) Path() string { return s.path }

// FilesDir is where uploaded drawings are kept.
func (s *Store) FilesDir() string { return s.files }

// Read runs fn against the register under a read lock. fn must not keep the
// pointer or change anything behind it.
func (s *Store) Read(fn func(r *drawings.Register)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.register)
}

// Write runs fn against the register under a write lock and saves the file if
// fn succeeds. Nothing is saved if fn fails, and the domain validates every
// edit before it touches a row, so a rejected edit leaves memory untouched too.
func (s *Store) Write(fn func(r *drawings.Register) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(s.register); err != nil {
		return err
	}
	return s.save()
}

// save writes the data file atomically: a temporary file in the same
// directory, flushed to disk, then renamed over the target.
func (s *Store) save() error {
	raw, err := json.MarshalIndent(s.register, "", "  ")
	if err != nil {
		return fmt.Errorf("could not encode the register: %w", err)
	}
	raw = append(raw, '\n')
	return writeAtomic(s.path, func(f *os.File) error {
		_, err := f.Write(raw)
		return err
	})
}

// SaveFile stores an uploaded drawing under its SHA-256 and returns the
// reference to record against the revision. The same bytes uploaded twice are
// stored once.
func (s *Store) SaveFile(name string, src io.Reader) (drawings.FileRef, error) {
	hash := sha256.New()
	var size int64
	err := writeAtomicTo(s.files, func(f *os.File) error {
		n, err := io.Copy(io.MultiWriter(f, hash), io.LimitReader(src, maxFileBytes+1))
		size = n
		if err != nil {
			return fmt.Errorf("could not receive the file: %w", err)
		}
		if n == 0 {
			return errors.New("the file is empty")
		}
		if n > maxFileBytes {
			return fmt.Errorf("the file is larger than %d MiB", maxFileBytes>>20)
		}
		return nil
	}, func() string { return filepath.Join(s.files, hex.EncodeToString(hash.Sum(nil))) })
	if err != nil {
		return drawings.FileRef{}, err
	}
	return drawings.FileRef{Name: filepath.Base(name), SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size}, nil
}

// OpenFile opens a stored drawing by its hash.
func (s *Store) OpenFile(sha string) (*os.File, error) {
	if !validSHA(sha) {
		return nil, fmt.Errorf("%q is not a file reference", sha)
	}
	return os.Open(filepath.Join(s.files, sha))
}

// RemoveFile deletes a stored drawing that no revision refers to, so a refused
// upload leaves nothing behind.
func (s *Store) RemoveFile(sha string) {
	if validSHA(sha) {
		_ = os.Remove(filepath.Join(s.files, sha))
	}
}

func validSHA(sha string) bool {
	if len(sha) != 64 {
		return false
	}
	_, err := hex.DecodeString(sha)
	return err == nil && strings.ToLower(sha) == sha
}

func writeAtomic(target string, fill func(*os.File) error) error {
	return writeAtomicTo(filepath.Dir(target), fill, func() string { return target })
}

// writeAtomicTo writes a temporary file in dir with owner-only permissions,
// flushes it, and renames it to the path target returns once fill is done, so
// the name can depend on what was written. The register and the drawings are a
// customer's documents: readable by their owner and nobody else.
func writeAtomicTo(dir string, fill func(*os.File) error, target func() string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write in %s: %w", dir, err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName) // harmless once the rename has happened

	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", tmpName, err)
	}
	if err := fill(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", tmpName, err)
	}
	dest := target()
	if err := os.Rename(tmpName, dest); err != nil {
		return fmt.Errorf("could not replace %s: %w", dest, err)
	}
	return nil
}
