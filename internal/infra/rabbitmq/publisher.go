package rabbitmq

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	domainoutbox "github.com/Tidehyc/gorangefeed/internal/domain/outbox"
	amqp "github.com/rabbitmq/amqp091-go"
)

// Publisher handles reliable message publishing to RabbitMQ with deferred publisher confirms.
type Publisher struct {
	conn     *amqp.Connection
	exchange string
	channel  *amqp.Channel
	mu       sync.Mutex
	timeout  time.Duration
}

// NewPublisher initializes a RabbitMQ publisher and declares the topic exchange.
func NewPublisher(conn *amqp.Connection, exchange string) (*Publisher, error) {
	if conn == nil || conn.IsClosed() {
		return nil, errors.New("rabbitmq connection is closed or nil")
	}
	if exchange == "" {
		exchange = ExchangeEvents
	}

	p := &Publisher{
		conn:     conn,
		exchange: exchange,
		timeout:  5 * time.Second,
	}
	if err := p.openChannelLocked(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *Publisher) openChannelLocked() error {
	if p.conn == nil || p.conn.IsClosed() {
		return errors.New("rabbitmq connection is closed or nil")
	}
	ch, err := p.conn.Channel()
	if err != nil {
		return fmt.Errorf("failed to open rabbitmq channel: %w", err)
	}

	if err := ch.ExchangeDeclare(
		p.exchange,
		"topic",
		true,  // durable
		false, // auto-deleted
		false, // internal
		false, // no-wait
		nil,   // arguments
	); err != nil {
		_ = ch.Close()
		return fmt.Errorf("failed to declare exchange %s: %w", p.exchange, err)
	}

	if err := ch.Confirm(false); err != nil {
		_ = ch.Close()
		return fmt.Errorf("failed to put channel into confirm mode: %w", err)
	}

	p.channel = ch
	return nil
}

// Publish sends an outbox event to RabbitMQ using its EventType as the routing key,
// waiting for the per-publish deferred confirmation ACK to guarantee persistence without
// confirmation desynchronization across timeouts.
func (p *Publisher) Publish(ctx context.Context, event *domainoutbox.Event) error {
	if event == nil {
		return errors.New("cannot publish nil event")
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if p.channel == nil || p.channel.IsClosed() {
		if err := p.openChannelLocked(); err != nil {
			return fmt.Errorf("rabbitmq publisher channel unavailable: %w", err)
		}
	}

	routingKey := event.EventType
	msg := amqp.Publishing{
		DeliveryMode: amqp.Persistent,
		ContentType:  "application/json",
		MessageId:    event.EventID,
		Timestamp:    event.CreatedAt,
		Body:         event.Payload,
	}

	publishCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	dc, err := p.channel.PublishWithDeferredConfirmWithContext(
		publishCtx,
		p.exchange,
		routingKey,
		false, // mandatory
		false, // immediate
		msg,
	)
	if err != nil {
		return fmt.Errorf("failed to publish event %s: %w", event.EventID, err)
	}
	if dc == nil {
		return fmt.Errorf("rabbitmq deferred confirmation unavailable for event %s", event.EventID)
	}

	ack, err := dc.WaitContext(publishCtx)
	if err != nil {
		return fmt.Errorf("timeout or cancelled waiting for rabbitmq confirm of event %s: %w", event.EventID, err)
	}
	if !ack {
		return fmt.Errorf("rabbitmq nack received for event %s", event.EventID)
	}
	return nil
}

// Close closes the underlying AMQP channel.
func (p *Publisher) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.channel != nil && !p.channel.IsClosed() {
		return p.channel.Close()
	}
	return nil
}
