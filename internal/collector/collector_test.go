package collector_test

import (
	"context"
	"testing"
	"time"

	"android-sysmon/internal/collector"
	"android-sysmon/internal/event"
)

// fakeCollector verifies the Collector interface shape: Name,
// Interval and Collect must be enough to implement it.
type fakeCollector struct {
	name  string
	every time.Duration
	fn    func(ctx context.Context) ([]event.Event, error)
}

func (f *fakeCollector) Name() string            { return f.name }
func (f *fakeCollector) Interval() time.Duration { return f.every }
func (f *fakeCollector) Collect(ctx context.Context) ([]event.Event, error) {
	return f.fn(ctx)
}

// Compile-time assertion: *fakeCollector implements collector.Collector.
var _ collector.Collector = (*fakeCollector)(nil)

func TestCollectorInterfaceShape(t *testing.T) {
	c := &fakeCollector{
		name:  "host",
		every: 5 * time.Second,
		fn: func(ctx context.Context) ([]event.Event, error) {
			return []event.Event{event.New(event.TypeHostMetrics, event.SeverityInfo, "host", nil)}, nil
		},
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	if c.Name() != "host" {
		t.Errorf("Name() = %q, want %q", c.Name(), "host")
	}
	if c.Interval() != 5*time.Second {
		t.Errorf("Interval() = %v, want 5s", c.Interval())
	}
	events, err := c.Collect(ctx)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(events) != 1 || events[0].Type != event.TypeHostMetrics {
		t.Errorf("Collect returned %+v", events)
	}
}
