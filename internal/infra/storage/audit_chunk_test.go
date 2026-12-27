package storage

import (
	"bytes"
	"crypto/md5"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	domainupload "github.com/Tidehyc/gorangefeed/internal/domain/upload"
)

// TestAudit_ChunkStorage_SanitizeIDRejectsEmptyAndDot verifies that CleanSession("") and
// CleanSession(".") cannot wipe the shared uploads/tmp directory.
func TestAudit_ChunkStorage_SanitizeIDRejectsEmptyAndDot(t *testing.T) {
	baseDir := t.TempDir()
	cs, err := NewChunkStorage(baseDir)
	if err != nil {
		t.Fatalf("NewChunkStorage: %v", err)
	}

	victimData := []byte("victim-chunk-data")
	victimHash := fmt.Sprintf("%x", md5.Sum(victimData))
	if _, err := cs.SaveChunk("victim-session", 0, victimHash, bytes.NewReader(victimData)); err != nil {
		t.Fatalf("SaveChunk victim: %v", err)
	}

	for _, badID := range []string{"", ".", "..", "a/b", "a\\b", "bad id"} {
		if err := cs.CleanSession(badID); err == nil {
			t.Errorf("CleanSession(%q) returned nil error, want error", badID)
		}
	}

	victimChunkPath := filepath.Join(baseDir, "tmp", "victim-session", "0")
	if _, err := os.Stat(victimChunkPath); err != nil {
		t.Fatalf("victim chunk was destroyed by CleanSession: %v", err)
	}
}

// TestAudit_ChunkStorage_SaveChunkFailureDoesNotDeleteValidChunk verifies that a failed or
// corrupted retry for an existing chunk index does not truncate/delete the previously valid chunk.
func TestAudit_ChunkStorage_SaveChunkFailureDoesNotDeleteValidChunk(t *testing.T) {
	baseDir := t.TempDir()
	cs, err := NewChunkStorage(baseDir)
	if err != nil {
		t.Fatalf("NewChunkStorage: %v", err)
	}

	validData := []byte("valid-original-chunk")
	validHash := fmt.Sprintf("%x", md5.Sum(validData))
	if _, err := cs.SaveChunk("sess-atomic", 0, validHash, bytes.NewReader(validData)); err != nil {
		t.Fatalf("SaveChunk valid: %v", err)
	}

	// Retry same chunk index with wrong MD5: must fail without destroying the original valid file.
	_, err = cs.SaveChunk("sess-atomic", 0, "00000000000000000000000000000000", bytes.NewReader([]byte("corrupt")))
	if !errors.Is(err, domainupload.ErrChunkHashMismatch) {
		t.Fatalf("SaveChunk corrupt err = %v, want ErrChunkHashMismatch", err)
	}

	chunkPath := filepath.Join(baseDir, "tmp", "sess-atomic", "0")
	got, err := os.ReadFile(chunkPath)
	if err != nil {
		t.Fatalf("original valid chunk missing after failed overwrite: %v", err)
	}
	if !bytes.Equal(got, validData) {
		t.Fatalf("original valid chunk corrupted: got %q, want %q", got, validData)
	}
}
