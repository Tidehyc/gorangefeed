package rabbitmq

import (
	"context"
	"testing"
)

// TestAudit_Publisher_ValidationAndGuards validates nil guards on Publisher without requiring a
// live RabbitMQ broker. Full deferred-confirm timeout verification requires a running broker.
func TestAudit_Publisher_ValidationAndGuards(t *testing.T) {
	if _, err := NewPublisher(nil, ""); err == nil {
		t.Fatal("NewPublisher(nil, \"\") returned nil error, want error")
	}
	p := &Publisher{}
	if err := p.Publish(context.Background(), nil); err == nil {
		t.Fatal("Publish(ctx, nil) returned nil error, want error")
	}
}
