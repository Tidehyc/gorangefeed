package upload_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	domainupload "github.com/Tidehyc/gorangefeed/internal/domain/upload"
	"github.com/Tidehyc/gorangefeed/internal/infra/storage"
	serviceupload "github.com/Tidehyc/gorangefeed/internal/service/upload"
)

type ctxAwareSessionRepo struct {
	*mockSessionRepo
	failCompletedOnce bool
	failedCompleted   bool
}

func (r *ctxAwareSessionRepo) TransitionStatus(ctx context.Context, uploadID string, expectedStatus, newStatus domainupload.UploadStatus, playURL string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("transition %d->%d aborted by canceled ctx: %w", expectedStatus, newStatus, err)
	}
	if r.failCompletedOnce && !r.failedCompleted && expectedStatus == domainupload.UploadStatusMerging && newStatus == domainupload.UploadStatusCompleted {
		r.failedCompleted = true
		return false, errors.New("transient db error marking completed")
	}
	return r.mockSessionRepo.TransitionStatus(ctx, uploadID, expectedStatus, newStatus, playURL)
}

type failingMergeStorage struct {
	cancel func()
}

func (f *failingMergeStorage) SaveChunk(string, int, string, io.Reader) (int64, error) {
	return 0, nil
}
func (f *failingMergeStorage) MergeChunks(string, int, int64) (string, int64, error) {
	if f.cancel != nil {
		f.cancel()
	}
	return "", 0, errors.New("disk merge error")
}
func (f *failingMergeStorage) CleanSession(string) error { return nil }

// TestAudit_Complete_RollbackSurvivesCanceledContext verifies that a merge failure rolls the
// session back from Merging to Uploading even if the caller's request context was canceled.
func TestAudit_Complete_RollbackSurvivesCanceledContext(t *testing.T) {
	baseRepo := newMockSessionRepo()
	repo := &ctxAwareSessionRepo{mockSessionRepo: baseRepo}
	bitmap := newMockBitmapStore()
	locker := newMockMergeLocker()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stor := &failingMergeStorage{cancel: cancel}
	svc := serviceupload.NewService(repo, bitmap, locker, stor)

	sess := &domainupload.UploadSession{
		UploadID:    "sess-rollback-ctx",
		UserID:      101,
		FileHash:    "hash-1",
		FileName:    "video.mp4",
		FileSize:    100,
		ChunkSize:   100,
		TotalChunks: 1,
		Status:      domainupload.UploadStatusUploading,
		ExpireAt:    time.Now().Add(time.Hour),
	}
	if err := repo.Create(context.Background(), sess); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := bitmap.SetChunk(context.Background(), sess.UploadID, 0); err != nil {
		t.Fatalf("SetChunk: %v", err)
	}

	if _, err := svc.Complete(ctx, 101, sess.UploadID); err == nil {
		t.Fatalf("expected Complete to return merge error")
	}

	after, err := repo.FindByUploadID(context.Background(), sess.UploadID)
	if err != nil {
		t.Fatalf("FindByUploadID: %v", err)
	}
	if after.Status != domainupload.UploadStatusUploading {
		t.Fatalf("session status = %d, want %d (stuck in Merging after canceled ctx)", after.Status, domainupload.UploadStatusUploading)
	}
}

// TestAudit_Complete_DBFailureRollsBackRemovesMergedAndKeepsChunks verifies that when
// TransitionStatus(Merging->Completed) fails, chunks stay intact for retry, the merged MP4 file
// is removed, and the session returns to Uploading so a subsequent retry succeeds cleanly.
func TestAudit_Complete_DBFailureRollsBackRemovesMergedAndKeepsChunks(t *testing.T) {
	baseDir := t.TempDir()
	cs, err := storage.NewChunkStorage(baseDir)
	if err != nil {
		t.Fatalf("NewChunkStorage: %v", err)
	}

	repo := &ctxAwareSessionRepo{
		mockSessionRepo:   newMockSessionRepo(),
		failCompletedOnce: true,
	}
	bitmap := newMockBitmapStore()
	locker := newMockMergeLocker()
	svc := serviceupload.NewService(repo, bitmap, locker, cs)

	ctx := context.Background()
	uploadID := "sess-db-fail-retry"
	chunkData := []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2mp41")
	chunkHash := fmt.Sprintf("%x", md5.Sum(chunkData))

	sess := &domainupload.UploadSession{
		UploadID:    uploadID,
		UserID:      202,
		FileHash:    "hash-retry",
		FileName:    "retry.mp4",
		FileSize:    int64(len(chunkData)),
		ChunkSize:   len(chunkData),
		TotalChunks: 1,
		Status:      domainupload.UploadStatusUploading,
		ExpireAt:    time.Now().Add(time.Hour),
	}
	if err := repo.Create(ctx, sess); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := svc.UploadChunk(ctx, 202, uploadID, 0, chunkHash, bytes.NewReader(chunkData)); err != nil {
		t.Fatalf("UploadChunk: %v", err)
	}

	// First Complete fails when marking Completed in DB.
	if _, err := svc.Complete(ctx, 202, uploadID); err == nil {
		t.Fatalf("expected first Complete to fail on DB Completed transition")
	}

	afterFail, err := repo.FindByUploadID(ctx, uploadID)
	if err != nil {
		t.Fatalf("FindByUploadID: %v", err)
	}
	if afterFail.Status != domainupload.UploadStatusUploading {
		t.Errorf("after DB failure status = %d, want %d", afterFail.Status, domainupload.UploadStatusUploading)
	}

	// Merged mp4 artifact must be cleaned up on rollback.
	var mp4Files []string
	_ = filepath.Walk(filepath.Join(baseDir, "videos"), func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && strings.HasSuffix(p, ".mp4") {
			mp4Files = append(mp4Files, p)
		}
		return nil
	})
	if len(mp4Files) != 0 {
		t.Errorf("expected merged mp4 removed on DB failure rollback, found: %v", mp4Files)
	}

	// Temp chunks must still exist so retry can succeed.
	tmpDir := filepath.Join(baseDir, "tmp", uploadID)
	if _, err := os.Stat(tmpDir); err != nil {
		t.Fatalf("expected tmpDir %s preserved for retry after DB failure, got err: %v", tmpDir, err)
	}

	// Retry Complete succeeds now that DB recovers, and cleans up tmpDir afterward.
	res, err := svc.Complete(ctx, 202, uploadID)
	if err != nil {
		t.Fatalf("retry Complete failed: %v", err)
	}
	if res.PlayURL == "" {
		t.Fatalf("expected non-empty PlayURL on retry Complete")
	}
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Fatalf("expected tmpDir %s cleaned up after successful Completed commit, got err: %v", tmpDir, err)
	}
}
