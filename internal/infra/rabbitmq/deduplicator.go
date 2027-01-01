package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-sql-driver/mysql"
	"gorm.io/gorm"
)

// Deduplicator defines transactional idempotency contracts on the consumed_events table.
type Deduplicator interface {
	// MarkConsumed records (eventID, consumerGroup) into consumed_events.
	// Returns (isNew: true, err: nil) if successfully recorded for the first time for that group.
	// Returns (isNew: false, err: nil) if already consumed by that group (duplicate replay).
	// Consumers call this last, once their side effects have landed.
	MarkConsumed(ctx context.Context, consumerGroup string, eventID string) (bool, error)

	// IsConsumed checks if an event has already been consumed by consumerGroup.
	IsConsumed(ctx context.Context, consumerGroup string, eventID string) (bool, error)

	// PurgeConsumedBefore deletes markers consumed strictly before cutoff and returns the number of
	// rows removed. Markers are only needed to cover the broker's redelivery window, so keeping
	// them forever is dead weight.
	PurgeConsumedBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

const maxConsumerGroupLen = 64

type gormDeduplicator struct {
	db *gorm.DB
}

// NewDeduplicator creates a new consumer deduplicator backed by MySQL.
func NewDeduplicator(db *gorm.DB) Deduplicator {
	return &gormDeduplicator{db: db}
}

func validateDedupKeys(consumerGroup, eventID string) error {
	if consumerGroup == "" {
		return errors.New("consumer group cannot be empty")
	}
	if len(consumerGroup) > maxConsumerGroupLen {
		return fmt.Errorf("consumer group exceeds %d bytes", maxConsumerGroupLen)
	}
	if eventID == "" {
		return errors.New("event ID cannot be empty")
	}
	return nil
}

func (d *gormDeduplicator) MarkConsumed(ctx context.Context, consumerGroup string, eventID string) (bool, error) {
	if err := validateDedupKeys(consumerGroup, eventID); err != nil {
		return false, err
	}

	err := d.db.WithContext(ctx).Exec(
		"INSERT INTO consumed_events (event_id, consumer_group, consumed_at) VALUES (?, ?, ?)",
		eventID,
		consumerGroup,
		time.Now(),
	).Error

	if err != nil {
		var mysqlErr *mysql.MySQLError
		if errors.As(err, &mysqlErr) && mysqlErr.Number == 1062 {
			// Duplicate primary key: event already consumed by this consumer group
			return false, nil
		}
		return false, fmt.Errorf("failed to mark consumed event %s for group %s: %w", eventID, consumerGroup, err)
	}

	return true, nil
}

func (d *gormDeduplicator) IsConsumed(ctx context.Context, consumerGroup string, eventID string) (bool, error) {
	if err := validateDedupKeys(consumerGroup, eventID); err != nil {
		return false, err
	}

	var count int64
	err := d.db.WithContext(ctx).Table("consumed_events").
		Where("event_id = ? AND consumer_group = ?", eventID, consumerGroup).
		Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("failed to check consumed event %s for group %s: %w", eventID, consumerGroup, err)
	}

	return count > 0, nil
}

func (d *gormDeduplicator) PurgeConsumedBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if cutoff.IsZero() {
		return 0, errors.New("purge cutoff cannot be zero")
	}

	result := d.db.WithContext(ctx).Exec(
		"DELETE FROM consumed_events WHERE consumed_at < ?",
		cutoff,
	)
	if result.Error != nil {
		return 0, fmt.Errorf("failed to purge consumed events before %s: %w", cutoff.Format(time.RFC3339), result.Error)
	}

	return result.RowsAffected, nil
}
