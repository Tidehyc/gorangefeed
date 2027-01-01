package creator_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	domaincreator "github.com/Tidehyc/gorangefeed/internal/domain/creator"
	httpcreator "github.com/Tidehyc/gorangefeed/internal/http/creator"
	servicecreator "github.com/Tidehyc/gorangefeed/internal/service/creator"
)

func TestAudit_M9_CreatorHandlerMapsURLErrorsTo400(t *testing.T) {
	errs := []error{
		domaincreator.ErrInvalidDraftPlayURL,
		domaincreator.ErrInvalidDraftCoverURL,
		domaincreator.ErrDraftPlayURLTooLong,
		domaincreator.ErrDraftCoverURLTooLong,
	}

	for _, targetErr := range errs {
		t.Run(targetErr.Error(), func(t *testing.T) {
			mockSvc := &mockCreatorService{
				saveDraftFn: func(context.Context, int64, servicecreator.SaveDraftRequest) (*domaincreator.Draft, error) {
					return nil, targetErr
				},
			}
			r := setupTestRouter(mockSvc, 101)
			body, _ := json.Marshal(httpcreator.SaveDraftRequestPayload{
				Title:   "t",
				PlayURL: "javascript:alert(1)",
			})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/creator/drafts", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected 400 Bad Request for %v, got %d: %s", targetErr, w.Code, w.Body.String())
			}
		})
	}
}
