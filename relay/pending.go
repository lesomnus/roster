package relay

import (
	"context"
	"sync"
	"time"

	"github.com/lesomnus/payday/pdid"
)

// Pending keeps what a begin was answered until its poll is over
// ([Relay.Minting]).
//
// An error of any of the three goes to the app's log as it is, so it names
// neither the handle nor the device code: each is a secret.
type Pending interface {
	// Keep holds `w` under `handle`, a name nothing was kept under before.
	Keep(ctx context.Context, handle string, w Waiting) error

	// Find is what is kept under `handle`, and false where nothing is.
	Find(ctx context.Context, handle string) (Waiting, bool, error)

	// Drop forgets `handle`; one that is not kept is no error.
	Drop(ctx context.Context, handle string) error
}

// Waiting is one code the front door gave, waiting for somebody's answer.
type Waiting struct {
	Holder     pdid.Id   // who began it
	DeviceCode string    // the front door's, never sent to the page
	Expires    time.Time // when the front door says it lapses
}

// memory is [Pending] in this process. It sweeps what has lapsed each time
// something is kept, so it holds no more than the front door has codes alive
// for this app.
type memory struct {
	mu   sync.Mutex
	kept map[string]Waiting
}

func newMemory() *memory { return &memory{kept: map[string]Waiting{}} }

func (m *memory) Keep(_ context.Context, handle string, w Waiting) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	for k, v := range m.kept {
		if !now.Before(v.Expires) {
			delete(m.kept, k)
		}
	}
	m.kept[handle] = w

	return nil
}

func (m *memory) Find(_ context.Context, handle string) (Waiting, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w, ok := m.kept[handle]

	return w, ok, nil
}

func (m *memory) Drop(_ context.Context, handle string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.kept, handle)

	return nil
}
