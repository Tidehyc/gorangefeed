package storage

import (
	"crypto/md5"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	domainupload "github.com/Tidehyc/gorangefeed/internal/domain/upload"
	"github.com/google/uuid"
)

// ChunkStorage manages temporary chunk files, validation, streaming merge, and MP4 sniffing.
type ChunkStorage struct {
	baseDir string
}

// NewChunkStorage initializes a chunk storage instance and ensures required directory hierarchy.
func NewChunkStorage(baseDir string) (*ChunkStorage, error) {
	cleanDir := filepath.Clean(baseDir)
	tmpDir := filepath.Join(cleanDir, "tmp")
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("create tmp storage dir %s failed: %w", tmpDir, err)
	}
	videoDir := filepath.Join(cleanDir, "videos")
	if err := os.MkdirAll(videoDir, 0o755); err != nil {
		return nil, fmt.Errorf("create video storage dir %s failed: %w", videoDir, err)
	}
	return &ChunkStorage{baseDir: cleanDir}, nil
}

// sanitizeID ensures identifier is non-empty and contains only [a-zA-Z0-9_-] to prevent path traversal
// and directory-root wipes (e.g. "" or ".").
func sanitizeID(id string) error {
	if id == "" || id == "." || id == ".." {
		return fmt.Errorf("invalid path id: %q", id)
	}
	for _, r := range id {
		isAlphaNum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlphaNum && r != '-' && r != '_' {
			return fmt.Errorf("invalid path characters in id: %s", id)
		}
	}
	return nil
}

// SaveChunk writes a single chunk to an isolated temp file, enforces size and MD5 validation,
// and atomically renames it into place so failed or concurrent retries cannot corrupt a valid chunk.
func (s *ChunkStorage) SaveChunk(uploadID string, chunkIndex int, expectedMD5 string, src io.Reader) (int64, error) {
	if err := sanitizeID(uploadID); err != nil {
		return 0, err
	}
	if chunkIndex < 0 {
		return 0, domainupload.ErrInvalidChunkIndex
	}

	tmpDir := filepath.Join(s.baseDir, "tmp", uploadID)
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return 0, fmt.Errorf("failed to create session tmp dir: %w", err)
	}

	chunkPath := filepath.Join(tmpDir, fmt.Sprintf("%d", chunkIndex))
	dst, err := os.CreateTemp(tmpDir, fmt.Sprintf(".chunk-%d-*", chunkIndex))
	if err != nil {
		return 0, fmt.Errorf("failed to create temp chunk file: %w", err)
	}
	tempPath := dst.Name()
	cleanupTemp := true
	defer func() {
		if cleanupTemp {
			_ = os.Remove(tempPath)
		}
	}()

	hasher := md5.New()
	multiWriter := io.MultiWriter(dst, hasher)

	written, err := io.Copy(multiWriter, io.LimitReader(src, domainupload.MaxFileSize+1))
	_ = dst.Close()
	if err != nil {
		return 0, fmt.Errorf("failed to write chunk file: %w", err)
	}
	if written > domainupload.MaxFileSize {
		return 0, domainupload.ErrFileSizeExceeded
	}

	actualHash := fmt.Sprintf("%x", hasher.Sum(nil))
	if expectedMD5 != "" && !strings.EqualFold(actualHash, expectedMD5) {
		return 0, domainupload.ErrChunkHashMismatch
	}

	if err := os.Rename(tempPath, chunkPath); err != nil {
		return 0, fmt.Errorf("failed to commit chunk file: %w", err)
	}
	cleanupTemp = false

	return written, nil
}

// MergeChunks sequentially concatenates all chunks into a final MP4 video file, validates its magic number,
// and deletes temporary chunks.
func (s *ChunkStorage) MergeChunks(uploadID string, totalChunks int, authorID int64) (string, int64, error) {
	if err := sanitizeID(uploadID); err != nil {
		return "", 0, err
	}
	if totalChunks <= 0 {
		return "", 0, domainupload.ErrInvalidTotalChunks
	}

	dateFolder := time.Now().Format("20060102")
	authorFolder := strconv.FormatInt(authorID, 10)
	destDir := filepath.Join(s.baseDir, "videos", authorFolder, dateFolder)
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("failed to create dest video dir: %w", err)
	}

	videoID := uuid.NewString()
	destPath := filepath.Join(destDir, videoID+".mp4")
	relURL := fmt.Sprintf("/media/videos/%d/%s/%s.mp4", authorID, dateFolder, videoID)

	destFile, err := os.OpenFile(destPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return "", 0, fmt.Errorf("failed to create destination file: %w", err)
	}

	var totalWritten int64
	tmpDir := filepath.Join(s.baseDir, "tmp", uploadID)

	for i := 0; i < totalChunks; i++ {
		chunkPath := filepath.Join(tmpDir, fmt.Sprintf("%d", i))
		cf, err := os.Open(chunkPath)
		if err != nil {
			_ = destFile.Close()
			_ = os.Remove(destPath)
			return "", 0, fmt.Errorf("missing chunk %d: %w", i, err)
		}

		n, err := io.Copy(destFile, io.LimitReader(cf, domainupload.MaxFileSize-totalWritten+1))
		_ = cf.Close()
		if err != nil {
			_ = destFile.Close()
			_ = os.Remove(destPath)
			return "", 0, fmt.Errorf("error copying chunk %d: %w", i, err)
		}
		totalWritten += n
		if totalWritten > domainupload.MaxFileSize {
			_ = destFile.Close()
			_ = os.Remove(destPath)
			return "", 0, domainupload.ErrFileSizeExceeded
		}
	}

	if err := destFile.Sync(); err != nil {
		_ = destFile.Close()
		_ = os.Remove(destPath)
		return "", 0, fmt.Errorf("failed to sync merged file: %w", err)
	}
	_ = destFile.Close()

	// Sniff magic number on merged artifact (verify ISO/IEC 14496-12 ftyp box)
	mergedFile, err := os.Open(destPath)
	if err != nil {
		_ = os.Remove(destPath)
		return "", 0, fmt.Errorf("failed to reopen merged file for sniffing: %w", err)
	}
	headerBuf := make([]byte, 16)
	readBytes, err := io.ReadFull(mergedFile, headerBuf)
	_ = mergedFile.Close()
	if err != nil || readBytes < 12 || string(headerBuf[4:8]) != "ftyp" {
		_ = os.Remove(destPath)
		return "", 0, domainupload.ErrCorruptedMergedFile
	}

	// Caller (service.Complete) cleans up tmpDir only after the DB commits Completed so a
	// transient DB failure can roll back and retry from intact chunks.
	return relURL, totalWritten, nil
}

// RemoveMergedFile removes a previously merged MP4 artifact identified by its /media/videos/ URL.
// It rejects paths outside the videos subdirectory to prevent arbitrary deletion.
func (s *ChunkStorage) RemoveMergedFile(playURL string) error {
	const prefix = "/media/videos/"
	if !strings.HasPrefix(playURL, prefix) {
		return fmt.Errorf("invalid merged video url: %q", playURL)
	}
	rel := strings.TrimPrefix(playURL, prefix)
	cleanRel := filepath.Clean(filepath.FromSlash(rel))
	if cleanRel == "." || cleanRel == ".." || filepath.IsAbs(cleanRel) || strings.HasPrefix(cleanRel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("invalid merged video path: %q", playURL)
	}
	videosRoot := filepath.Join(s.baseDir, "videos")
	fullPath := filepath.Join(videosRoot, cleanRel)
	if !strings.HasPrefix(fullPath, videosRoot+string(filepath.Separator)) {
		return fmt.Errorf("merged video path escapes storage root: %q", playURL)
	}
	if err := os.Remove(fullPath); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// CleanSession removes the temporary directory and all constituent chunks for uploadID.
func (s *ChunkStorage) CleanSession(uploadID string) error {
	if err := sanitizeID(uploadID); err != nil {
		return err
	}
	tmpDir := filepath.Join(s.baseDir, "tmp", uploadID)
	return os.RemoveAll(tmpDir)
}
