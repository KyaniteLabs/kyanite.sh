// Package backup creates and restores zip archives of story project directories.
package backup

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Backup represents a project backup
type Backup struct {
	Timestamp time.Time
	Path      string
	Size      int64
}

// GetBackupDir returns the backup directory for a project
func GetBackupDir(projectDir string) string {
	return filepath.Join(projectDir, ".syntax", "backups")
}

// CreateBackup creates a backup of the entire project
func CreateBackup(projectDir string) error {
	backupDir := GetBackupDir(projectDir)

	// Ensure backup directory exists
	if err := os.MkdirAll(backupDir, 0o750); err != nil {
		return fmt.Errorf("failed to create backup directory: %w", err)
	}

	// Create backup filename with timestamp
	timestamp := time.Now().Format("2006-01-02_15-04-05")
	backupPath := filepath.Clean(filepath.Join(backupDir, fmt.Sprintf("backup_%s.zip", timestamp)))

	// Create zip file
	zipFile, err := os.Create(backupPath) // #nosec G304 -- backupPath is inside project .syntax/backups with fixed format
	if err != nil {
		return fmt.Errorf("failed to create backup file: %w", err)
	}
	defer func() { _ = zipFile.Close() }()

	zipWriter := zip.NewWriter(zipFile)
	defer func() { _ = zipWriter.Close() }()

	projRoot, err := os.OpenRoot(projectDir)
	if err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("failed to open project root: %w", err)
	}
	defer func() { _ = projRoot.Close() }()

	// Walk through project directory and add files to zip
	err = filepath.Walk(projectDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// Skip backup directory itself
		if strings.Contains(path, filepath.Join(".syntax", "backups")) {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Skip directories
		if info.IsDir() {
			return nil
		}

		// Get relative path
		relPath, err := filepath.Rel(projectDir, path)
		if err != nil {
			return err
		}

		// Create zip entry
		zipEntry, err := zipWriter.Create(relPath)
		if err != nil {
			return err
		}

		// Copy file contents using root-scoped open to prevent symlink TOCTOU traversal
		file, err := projRoot.Open(relPath)
		if err != nil {
			return err
		}

		_, err = io.Copy(zipEntry, file)
		_ = file.Close()
		return err
	})

	if err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("failed to create backup: %w", err)
	}

	if err := zipWriter.Close(); err != nil {
		_ = os.Remove(backupPath)
		return fmt.Errorf("failed to finalize backup archive: %w", err)
	}

	return nil
}

// ListBackups returns a list of all backups for a project
func ListBackups(projectDir string) ([]Backup, error) {
	backupDir := GetBackupDir(projectDir)

	// Check if backup directory exists
	if _, err := os.Stat(backupDir); os.IsNotExist(err) {
		return []Backup{}, nil
	}

	// Read backup directory
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read backup directory: %w", err)
	}

	backups := []Backup{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".zip") {
			continue
		}

		// Parse timestamp from filename
		name := strings.TrimSuffix(entry.Name(), ".zip")
		name = strings.TrimPrefix(name, "backup_")
		timestamp, err := time.Parse("2006-01-02_15-04-05", name)
		if err != nil {
			// Skip files with invalid format
			continue
		}

		// Get file info
		info, err := entry.Info()
		if err != nil {
			continue
		}

		backups = append(backups, Backup{
			Timestamp: timestamp,
			Path:      filepath.Join(backupDir, entry.Name()),
			Size:      info.Size(),
		})
	}

	// Sort by timestamp (newest first)
	sort.Slice(backups, func(i, j int) bool {
		return backups[i].Timestamp.After(backups[j].Timestamp)
	})

	return backups, nil
}

// maxRestoreFileSize caps a single extracted backup entry at 100 MiB to guard against zip bombs.
const maxRestoreFileSize = 100 << 20

// RestoreBackup restores a project from a backup
func RestoreBackup(backupPath, projectDir string) error {
	cleanProjectDir := filepath.Clean(projectDir)

	// Open zip file
	zipReader, err := zip.OpenReader(backupPath)
	if err != nil {
		return fmt.Errorf("failed to open backup: %w", err)
	}
	defer func() { _ = zipReader.Close() }()

	// Fail closed on oversized declared entries before creating temp files or touching the project.
	if err := validateBackupEntries(zipReader.File); err != nil {
		return err
	}

	// Create temporary directory for extraction
	tempDir, err := os.MkdirTemp(filepath.Dir(cleanProjectDir), filepath.Base(cleanProjectDir)+"_restore_temp_*")
	if err != nil {
		return fmt.Errorf("failed to create temp directory: %w", err)
	}
	cleanupTemp := true
	defer func() {
		if cleanupTemp {
			_ = os.RemoveAll(tempDir)
		}
	}()

	// Extract all files into tempDir before touching the existing project or pre-restore backup.
	for _, file := range zipReader.File {
		if err := extractBackupEntry(file, tempDir); err != nil {
			return err
		}
	}

	// Backup current project (in case restore fails)
	currentBackup := cleanProjectDir + "_pre_restore_backup"
	if err := os.Rename(cleanProjectDir, currentBackup); err != nil {
		return fmt.Errorf("failed to backup current project: %w", err)
	}

	// Move restored project to original location
	if err := os.Rename(tempDir, cleanProjectDir); err != nil {
		// Restore from backup on error
		if rollbackErr := os.Rename(currentBackup, cleanProjectDir); rollbackErr != nil {
			return fmt.Errorf("failed to restore project: %w (rollback failed: %v)", err, rollbackErr)
		}
		return fmt.Errorf("failed to restore project: %w", err)
	}
	cleanupTemp = false

	// Remove pre-restore backup only after replacement succeeds
	_ = os.RemoveAll(currentBackup)

	return nil
}

func validateBackupEntries(files []*zip.File) error {
	for _, file := range files {
		if file.UncompressedSize64 > maxRestoreFileSize {
			return fmt.Errorf("backup entry %s exceeds max restore size (%d > %d bytes)", file.Name, file.UncompressedSize64, maxRestoreFileSize)
		}
	}
	return nil
}

func extractBackupEntry(file *zip.File, tempDir string) error {
	if file.UncompressedSize64 > maxRestoreFileSize {
		return fmt.Errorf("backup entry %s exceeds max restore size (%d > %d bytes)", file.Name, file.UncompressedSize64, maxRestoreFileSize)
	}

	// Create file path
	cleanTemp := filepath.Clean(tempDir)
	filePath := filepath.Clean(filepath.Join(cleanTemp, file.Name)) // #nosec G305 -- verified below with prefix check

	// Prevent zip-slip: ensure path stays within tempDir
	if !strings.HasPrefix(filePath, cleanTemp+string(os.PathSeparator)) {
		return fmt.Errorf("invalid file path in backup: %s", file.Name)
	}

	// Create parent directories
	if err := os.MkdirAll(filepath.Dir(filePath), 0o750); err != nil {
		return fmt.Errorf("failed to create directory: %w", err)
	}

	// Skip if it's a directory
	if file.FileInfo().IsDir() {
		return os.MkdirAll(filePath, 0o750)
	}

	// Extract file
	srcFile, err := file.Open()
	if err != nil {
		return fmt.Errorf("failed to open file in backup: %w", err)
	}

	dstFile, err := os.Create(filePath) // #nosec G304 -- filePath passed zip-slip containment check
	if err != nil {
		_ = srcFile.Close()
		return fmt.Errorf("failed to create file: %w", err)
	}

	// Read up to maxRestoreFileSize+1 bytes so spoofed headers exceeding the limit fail closed.
	n, copyErr := io.Copy(dstFile, io.LimitReader(srcFile, maxRestoreFileSize+1))
	_ = srcFile.Close()
	closeErr := dstFile.Close()

	if copyErr != nil {
		return fmt.Errorf("failed to extract file: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("failed to close extracted file: %w", closeErr)
	}
	if n > maxRestoreFileSize {
		return fmt.Errorf("backup entry %s exceeds max restore size (%d bytes)", file.Name, maxRestoreFileSize)
	}

	return nil
}

// DeleteBackup deletes a specific backup
func DeleteBackup(backupPath string) error {
	return os.Remove(backupPath)
}

// CleanOldBackups removes backups older than a specified duration
func CleanOldBackups(projectDir string, maxAge time.Duration) error {
	backups, err := ListBackups(projectDir)
	if err != nil {
		return err
	}

	now := time.Now()
	for _, backup := range backups {
		if now.Sub(backup.Timestamp) > maxAge {
			if err := DeleteBackup(backup.Path); err != nil {
				return err
			}
		}
	}

	return nil
}
