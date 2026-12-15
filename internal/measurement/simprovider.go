// SPDX-License-Identifier: AGPL-3.0-only

package measurement

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"sync"

	"github.com/Media-manager52/DisplayLab/internal/device"
	"github.com/Media-manager52/DisplayLab/internal/model"
	"github.com/Media-manager52/DisplayLab/internal/simulator"
)

// SimulatorProvider supplies simulated devices, one simulator per session.
// The simulator configuration (including its seed) is stored in the session
// context, so a session can always be reproduced.
type SimulatorProvider struct {
	mu   sync.Mutex
	sims map[string]*simulator.Sim
}

// NewSimulatorProvider returns an empty provider.
func NewSimulatorProvider() *SimulatorProvider {
	return &SimulatorProvider{sims: map[string]*simulator.Sim{}}
}

// ErrNoHardware is returned for sessions that need real instruments, which
// DisplayLab 0.1 does not support yet.
var ErrNoHardware = errors.New("measurement: hardware instruments are not supported in this version")

// MaxSeed is the largest simulator seed. Seeds stay within the range of
// integers that JSON clients (JavaScript numbers) represent exactly, so a
// seed shown in the UI or an export always reproduces the session.
const MaxSeed = 1<<53 - 1

// Describe implements DeviceProvider.
func (p *SimulatorProvider) Describe(req GrayscaleRequest) (model.SessionContext, error) {
	seed := req.Simulator.Seed
	if seed > MaxSeed {
		return model.SessionContext{}, fmt.Errorf("simulator seed must be at most %d", uint64(MaxSeed))
	}
	for seed == 0 {
		var b [8]byte
		_, _ = rand.Read(b[:]) // never fails (crypto/rand)
		seed = binary.LittleEndian.Uint64(b[:]) & MaxSeed
	}
	cfg, err := simulator.Profile(req.Simulator.Profile, seed)
	if err != nil {
		return model.SessionContext{}, err
	}
	sim, err := simulator.New(cfg)
	if err != nil {
		return model.SessionContext{}, err
	}
	return model.SessionContext{
		Simulated:  true,
		SignalPath: device.SignalPathSimulated,
		Meter:      sim.Meter().Info(),
		Generator:  sim.Generator().Info(),
		Simulator:  &cfg,
	}, nil
}

// Devices implements DeviceProvider.
func (p *SimulatorProvider) Devices(s model.Session) (Devices, error) {
	if s.Context.Simulator == nil {
		return Devices{}, ErrNoHardware
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	sim, ok := p.sims[s.ID]
	if !ok {
		var err error
		if sim, err = simulator.New(*s.Context.Simulator); err != nil {
			return Devices{}, fmt.Errorf("measurement: recreate simulator: %w", err)
		}
		p.sims[s.ID] = sim
	}
	return Devices{Meter: sim.Meter(), Generator: sim.Generator()}, nil
}

// Release implements DeviceProvider. A released session's simulator is
// recreated from its stored configuration if it is ever needed again.
func (p *SimulatorProvider) Release(sessionID string) {
	p.mu.Lock()
	delete(p.sims, sessionID)
	p.mu.Unlock()
}

// Snapshot returns the simulator state of a session, if it has one.
func (p *SimulatorProvider) Snapshot(sessionID string) (simulator.Snapshot, bool) {
	p.mu.Lock()
	sim, ok := p.sims[sessionID]
	p.mu.Unlock()
	if !ok {
		return simulator.Snapshot{}, false
	}
	return sim.Snapshot(), true
}
