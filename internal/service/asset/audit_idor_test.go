package asset_test

import (
	"context"
	"errors"
	"testing"

	domainasset "github.com/Tidehyc/gorangefeed/internal/domain/asset"
	domainoutbox "github.com/Tidehyc/gorangefeed/internal/domain/outbox"
	domainvideo "github.com/Tidehyc/gorangefeed/internal/domain/video"
	serviceasset "github.com/Tidehyc/gorangefeed/internal/service/asset"
)

// TestAudit_UnfavoriteVideo_RejectsOtherUsersFolder verifies that a user cannot remove a video
// from another user's favorite folder (IDOR protection matching FavoriteVideo).
func TestAudit_UnfavoriteVideo_RejectsOtherUsersFolder(t *testing.T) {
	favRepo := newMockFavoriteRepo()
	histRepo := newMockHistoryRepo()
	vidRepo := newMockVideoRepo()
	svc, err := serviceasset.NewService(favRepo, histRepo, vidRepo)
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	ctx := context.Background()
	videoID := int64(501)
	vidRepo.videos[videoID] = &domainvideo.Video{
		ID:       videoID,
		AuthorID: 10,
		Status:   domainvideo.VideoStatusPublished,
	}

	victimFolderID := int64(777)
	favRepo.folders[victimFolderID] = &domainasset.FavoriteFolder{
		ID:     victimFolderID,
		UserID: 100,
		Name:   "Victim Folder",
	}

	removeCalled := false
	favRepo.removeItemFunc = func(ctx context.Context, favoriteID, videoID int64, outboxEvent *domainoutbox.Event) (bool, error) {
		removeCalled = true
		return true, nil
	}

	attackerID := int64(200)
	removed, err := svc.UnfavoriteVideo(ctx, attackerID, videoID, &victimFolderID)
	if !errors.Is(err, domainasset.ErrFolderAccessDenied) {
		t.Fatalf("UnfavoriteVideo() err = %v, want ErrFolderAccessDenied (removed=%v, removeCalled=%v)", err, removed, removeCalled)
	}
	if removeCalled {
		t.Fatal("RemoveItem must not be called when folder belongs to another user")
	}
}
