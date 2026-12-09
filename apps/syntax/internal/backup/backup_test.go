package backup

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setupTestProject(t *testing.T) (projectDir string, origFilePath string, existingBackupPath string) {
	t.Helper()

	baseDir := t.TempDir()
	projectDir = filepath.Join(baseDir, "my-story")
	if err := os.MkdirAll(filepath.Join(projectDir, "scenes"), 0o750); err != nil {
		t.Fatalf("mkdir scenes: %v", err)
	}
	if err := os.MkdirAll(GetBackupDir(projectDir), 0o750); err != nil {
		t.Fatalf("mkdir backups: %v", err)
	}

	origFilePath = filepath.Join(projectDir, "scenes", "chapter1.md")
	if err := os.WriteFile(origFilePath, []byte("original chapter 1 text"), 0o600); err != nil {
		t.Fatalf("write original file: %v", err)
	}

	existingBackupPath = filepath.Join(GetBackupDir(projectDir), "backup_2026-01-01_00-00-00.zip")
	if err := os.WriteFile(existingBackupPath, []byte("existing-backup-sentinel"), 0o600); err != nil {
		t.Fatalf("write existing backup: %v", err)
	}

	return projectDir, origFilePath, existingBackupPath
}

func assertProjectIntact(t *testing.T, projectDir, origFilePath, existingBackupPath string) {
	t.Helper()

	got, err := os.ReadFile(origFilePath)
	if err != nil {
		t.Fatalf("expected original file to remain readable: %v", err)
	}
	if string(got) != "original chapter 1 text" {
		t.Fatalf("original file corrupted: got %q, want %q", string(got), "original chapter 1 text")
	}

	gotBackup, err := os.ReadFile(existingBackupPath)
	if err != nil {
		t.Fatalf("expected existing backup to remain readable: %v", err)
	}
	if string(gotBackup) != "existing-backup-sentinel" {
		t.Fatalf("existing backup corrupted: got %q", string(gotBackup))
	}

	// Ensure no leftover temp or pre-restore backup directories remain beside projectDir.
	parentEntries, err := os.ReadDir(filepath.Dir(projectDir))
	if err != nil {
		t.Fatalf("read parent dir: %v", err)
	}
	for _, entry := range parentEntries {
		name := entry.Name()
		if strings.Contains(name, "_restore_temp") || strings.Contains(name, "_pre_restore_backup") {
			t.Fatalf("unexpected leftover directory %q after failed restore", name)
		}
	}
}

func writeOversizedZip(t *testing.T, archivePath string, spoofHeaderSize bool) {
	t.Helper()

	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create archive: %v", err)
	}

	zw := zip.NewWriter(f)
	// Use Deflate with NoCompression so archive/zip creates valid deflate streams
	// (allowing spoofed UncompressedSize64 tests) without slow compression under -race.
	zw.RegisterCompressor(zip.Deflate, func(out io.Writer) (io.WriteCloser, error) {
		return flate.NewWriter(out, flate.NoCompression)
	})

	// Include a normal entry first so partial extraction would happen if headers aren't checked.
	w1, err := zw.Create("scenes/chapter1.md")
	if err != nil {
		_ = f.Close()
		t.Fatalf("create small zip entry: %v", err)
	}
	if _, err := w1.Write([]byte("replacement chapter 1")); err != nil {
		_ = f.Close()
		t.Fatalf("write small zip entry: %v", err)
	}

	w2, err := zw.CreateHeader(&zip.FileHeader{
		Name:   "scenes/oversized.bin",
		Method: zip.Deflate,
	})
	if err != nil {
		_ = f.Close()
		t.Fatalf("create oversized zip entry: %v", err)
	}
	if _, err := io.CopyN(w2, zeroReader{}, maxRestoreFileSize+1); err != nil {
		_ = f.Close()
		t.Fatalf("write oversized zip entry: %v", err)
	}

	if err := zw.Close(); err != nil {
		_ = f.Close()
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close archive file: %v", err)
	}

	if spoofHeaderSize {
		// Patch the Central Directory header's uncompressed size for "scenes/oversized.bin" to 10 bytes.
		info, err := os.Stat(archivePath)
		if err != nil {
			t.Fatalf("stat archive: %v", err)
		}
		tailOffset := max(int64(0), info.Size()-4096)
		rw, err := os.OpenFile(archivePath, os.O_RDWR, 0)
		if err != nil {
			t.Fatalf("open archive rw: %v", err)
		}
		defer func() { _ = rw.Close() }()

		tail := make([]byte, info.Size()-tailOffset)
		if _, err := rw.ReadAt(tail, tailOffset); err != nil {
			t.Fatalf("read central directory tail: %v", err)
		}

		sig := []byte{0x50, 0x4b, 0x01, 0x02}
		nameBytes := []byte("scenes/oversized.bin")
		patched := false
		for i := 0; i <= len(tail)-46-len(nameBytes); i++ {
			if bytes.Equal(tail[i:i+4], sig) && bytes.Equal(tail[i+46:i+46+len(nameBytes)], nameBytes) {
				var spoof [4]byte
				binary.LittleEndian.PutUint32(spoof[:], 10)
				if _, err := rw.WriteAt(spoof[:], tailOffset+int64(i)+24); err != nil {
					t.Fatalf("write spoofed size: %v", err)
				}
				patched = true
				break
			}
		}
		if !patched {
			t.Fatalf("failed to locate central directory header for oversized entry")
		}
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestRestoreBackupRejectsOversizedEntry(t *testing.T) {
	projectDir, origFilePath, existingBackupPath := setupTestProject(t)

	archivePath := filepath.Join(t.TempDir(), "oversized.zip")
	writeOversizedZip(t, archivePath, false)

	err := RestoreBackup(archivePath, projectDir)
	if err == nil {
		t.Fatal("RestoreBackup succeeded on archive with entry exceeding maxRestoreFileSize; expected error")
	}
	if !strings.Contains(err.Error(), "exceeds max restore size") {
		t.Fatalf("unexpected error for oversized entry: %v", err)
	}

	assertProjectIntact(t, projectDir, origFilePath, existingBackupPath)
}

func TestRestoreBackupRejectsSpoofedOversizedEntry(t *testing.T) {
	projectDir, origFilePath, existingBackupPath := setupTestProject(t)

	archivePath := filepath.Join(t.TempDir(), "spoofed_oversized.zip")
	writeOversizedZip(t, archivePath, true)

	// Confirm the zip header indeed reports <= maxRestoreFileSize so the stream copy check is exercised.
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		t.Fatalf("open spoofed archive: %v", err)
	}
	for _, f := range zr.File {
		if f.UncompressedSize64 > maxRestoreFileSize {
			_ = zr.Close()
			t.Fatalf("expected spoofed header size <= maxRestoreFileSize, got %d", f.UncompressedSize64)
		}
	}
	_ = zr.Close()

	err = RestoreBackup(archivePath, projectDir)
	if err == nil {
		t.Fatal("RestoreBackup succeeded on spoofed-header archive exceeding maxRestoreFileSize; expected error")
	}

	assertProjectIntact(t, projectDir, origFilePath, existingBackupPath)
}

func TestRestoreBackupRoundTrip(t *testing.T) {
	projectDir, origFilePath, _ := setupTestProject(t)

	if err := CreateBackup(projectDir); err != nil {
		t.Fatalf("CreateBackup failed: %v", err)
	}

	backups, err := ListBackups(projectDir)
	if err != nil {
		t.Fatalf("ListBackups failed: %v", err)
	}
	if len(backups) == 0 {
		t.Fatal("expected at least one created backup")
	}

	// Copy backup outside projectDir and mutate projectDir to verify restore replaces it.
	backupBytes, err := os.ReadFile(backups[0].Path)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	externalBackup := filepath.Join(t.TempDir(), "backup.zip")
	if err := os.WriteFile(externalBackup, backupBytes, 0o600); err != nil {
		t.Fatalf("write external backup: %v", err)
	}

	if err := os.WriteFile(origFilePath, []byte("mutated content"), 0o600); err != nil {
		t.Fatalf("mutate original file: %v", err)
	}

	if err := RestoreBackup(externalBackup, projectDir); err != nil {
		t.Fatalf("RestoreBackup failed: %v", err)
	}

	got, err := os.ReadFile(origFilePath)
	if err != nil {
		t.Fatalf("read restored file: %v", err)
	}
	if string(got) != "original chapter 1 text" {
		t.Fatalf("restored content mismatch: got %q, want %q", string(got), "original chapter 1 text")
	}
}

func TestRestoreBackupRejectsZipSlip(t *testing.T) {
	projectDir, origFilePath, existingBackupPath := setupTestProject(t)

	archivePath := filepath.Join(t.TempDir(), "zipslip.zip")
	f, err := os.Create(archivePath)
	if err != nil {
		t.Fatalf("create zip: %v", err)
	}
	zw := zip.NewWriter(f)
	w, err := zw.Create("../escaped.txt")
	if err != nil {
		t.Fatalf("create entry: %v", err)
	}
	if _, err := w.Write([]byte("evil")); err != nil {
		t.Fatalf("write entry: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip writer: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close zip file: %v", err)
	}

	if err := RestoreBackup(archivePath, projectDir); err == nil {
		t.Fatal("expected RestoreBackup to fail on zip-slip path")
	}

	assertProjectIntact(t, projectDir, origFilePath, existingBackupPath)
}
