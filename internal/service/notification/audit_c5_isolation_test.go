package notification_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	infrarabbitmq "github.com/Tidehyc/gorangefeed/internal/infra/rabbitmq"
	servicenotification "github.com/Tidehyc/gorangefeed/internal/service/notification"
)

// TestAudit_C5_CrossConsumerGroupIsolation reproduces the GF-C5 bug where two independent
// consumer groups (e.g. hot_rank and notifications) receive the same event_id from RabbitMQ
// fan-out. Marking the event consumed in one group must not suppress notification delivery.
func TestAudit_C5_CrossConsumerGroupIsolation(t *testing.T) {
	ctx := context.Background()
	repo := newMockRepo()
	dedup := newMockDeduplicator()

	consumer, err := servicenotification.NewConsumer(repo, nil, dedup, nil)
	if err != nil {
		t.Fatalf("NewConsumer: %v", err)
	}

	// Simulate hot_rank finishing first for the same fan-out event_id.
	if _, err := dedup.MarkConsumed(ctx, infrarabbitmq.ConsumerGroupHotRank, "evt-shared-like-1"); err != nil {
		t.Fatalf("hot_rank MarkConsumed: %v", err)
	}

	payload, _ := json.Marshal(servicenotification.LikeEventPayload{
		UserID:   200,
		VideoID:  500,
		AuthorID: 100,
		LikedAt:  time.Now().UTC(),
	})

	if err := consumer.HandleEvent(ctx, "evt-shared-like-1", infrarabbitmq.RoutingKeyInteractionLiked, payload); err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}

	if len(repo.items) != 1 {
		t.Fatalf("expected notification to be persisted despite hot_rank consuming same event_id, got %d items", len(repo.items))
	}

	// Replaying the same event_id within the notification group must be idempotently skipped.
	if err := consumer.HandleEvent(ctx, "evt-shared-like-1", infrarabbitmq.RoutingKeyInteractionLiked, payload); err != nil {
		t.Fatalf("replay HandleEvent: %v", err)
	}
	if len(repo.items) != 1 {
		t.Fatalf("expected idempotent replay to keep 1 item, got %d", len(repo.items))
	}
}
