package quill

import (
	"log"
	"math"
	"syscall"
	"time"

	"github.com/holoplot/go-evdev"
)

var debugMovement = false

// ScreenScaleProvider can be implemented by edge/monitor providers to adapt
// velocity dynamically to screen resolution and scaling.
type ScreenScaleProvider interface {
	ScreenScaleFactor() float64
}

type movementState struct {
	activeKey    evdev.EvCode  // Tracks most recently pressed active key
	activeX      evdev.EvCode  // Active horizontal key: KEY_H or KEY_L
	activeY      evdev.EvCode  // Active vertical key: KEY_J or KEY_K
	pressX       time.Duration // When the horizontal key went down; each axis accelerates on its own
	pressY       time.Duration // When the vertical key went down
	lastTime     time.Duration
	remainderX   float64
	remainderY   float64
	edgeProvider EdgeDistanceProvider
}

func (m *movementState) reset() {
	m.activeKey = 0
	m.activeX = 0
	m.activeY = 0
	m.pressX = 0
	m.pressY = 0
	m.lastTime = 0
	m.remainderX = 0
	m.remainderY = 0
}

func (m *movementState) isMoving() bool {
	return m.activeX != 0 || m.activeY != 0
}

func isXAxis(code evdev.EvCode) bool {
	return code == evdev.KEY_H || code == evdev.KEY_L
}

func isYAxis(code evdev.EvCode) bool {
	return code == evdev.KEY_J || code == evdev.KEY_K
}

func timevalToDuration(tv syscall.Timeval) time.Duration {
	return time.Duration(tv.Sec)*time.Second + time.Duration(tv.Usec)*time.Microsecond
}

func currentTimeDuration() time.Duration {
	now := time.Now()
	return time.Duration(now.Unix())*time.Second + time.Duration(now.Nanosecond())
}

// CalculateFriction evaluates the edge friction damping for inspection or plotting.
func CalculateFriction(distance, totalDim float64, held time.Duration) float64 {
	return calculateFriction(distance, totalDim, held)
}

// calculateFriction computes a friction damping factor in [0, maxFriction].
//   - As distance to the edge decreases within the edge zone (outer 35% of the screen),
//     the proximity factor P increases from 0 towards 1.
//   - As the hold duration increases, the duration factor T builds up smoothly towards 1.
func calculateFriction(distance, totalDim float64, held time.Duration) float64 {
	if totalDim <= 0 || distance < 0 {
		return 0
	}

	edgeZone := totalDim * 0.35
	if edgeZone <= 0 {
		return 0
	}

	var p float64
	if distance < edgeZone {
		p = (edgeZone - distance) / edgeZone
	}

	const frictionRampTime = 400 * time.Millisecond
	t := float64(held) / float64(frictionRampTime)
	if t > 1.0 {
		t = 1.0
	} else if t < 0 {
		t = 0
	}

	const maxFriction = 0.40
	return maxFriction * p * t
}

// step advances movement calculation to time t and emits any accumulated integer travel.
// The axes accelerate independently, so a direction added later starts slowly
// without changing the speed of the one already moving.
func (m *movementState) step(mode pointerMode, t time.Duration) []*evdev.InputEvent {
	if !m.isMoving() {
		return nil
	}

	dt := clampDuration(t-m.lastTime, 0, maxStepInterval)
	m.lastTime = t

	curve, scale := normalCurve, 1.0
	if mode == modePrecise {
		curve = preciseCurve
	} else if sp, ok := m.edgeProvider.(ScreenScaleProvider); ok && mode == modeNormal {
		// Adapt travel to the active monitor in normal mode
		if s := sp.ScreenScaleFactor(); s > 0 {
			scale = s
		}
	}

	heldX, heldY := max(t-m.pressX, 0), max(t-m.pressY, 0)
	var distX, distY float64
	if m.activeX != 0 {
		// A key pressed since the last step has not moved for all of dt.
		distX = scale * travel(curve, heldX, min(dt, heldX))
	}
	if m.activeY != 0 {
		distY = scale * travel(curve, heldY, min(dt, heldY))
	}

	// Limit the combined speed to that of the faster axis. At equal speeds this
	// is the usual 1/sqrt(2); while one axis is still slow it changes little, so
	// adding a direction does not cause a jolt.
	if distX > 0 && distY > 0 {
		limit := max(distX, distY) / math.Hypot(distX, distY)
		distX *= limit
		distY *= limit
	}

	var events []*evdev.InputEvent
	if e := m.emit(m.activeX, distX, heldX, &m.remainderX); e != nil {
		events = append(events, e)
	}
	if e := m.emit(m.activeY, distY, heldY, &m.remainderY); e != nil {
		events = append(events, e)
	}
	return events
}

// emit turns the travel of one axis into an event, after edge friction. Travel
// too small for a whole unit is kept in remainder.
func (m *movementState) emit(key evdev.EvCode, dist float64, held time.Duration, remainder *float64) *evdev.InputEvent {
	if key == 0 {
		return nil
	}
	if m.edgeProvider != nil {
		if distToEdge, totalDim, ok := m.edgeProvider.DistanceToEdge(key); ok {
			friction := calculateFriction(distToEdge, totalDim, held)
			dist *= 1.0 - friction
			if debugMovement {
				log.Printf("edge friction: distToEdge=%.1f totalDim=%.1f held=%v friction=%.3f", distToEdge, totalDim, held, friction)
			}
		}
	}

	whole, rem := takeWhole(dist + *remainder)
	*remainder = rem
	if whole == 0 {
		return nil
	}
	translation := evKeyToTranslation[key]
	return &evdev.InputEvent{
		Type:  evdev.EV_REL,
		Code:  translation.code,
		Value: whole * translation.value,
	}
}

func (m *movementState) handle(mode pointerMode, iEvent *evdev.InputEvent) []*evdev.InputEvent {
	translation, ok := evKeyToTranslation[iEvent.Code]
	if !ok {
		return nil
	}

	t := timevalToDuration(iEvent.Time)

	switch iEvent.Value {
	case evPress:
		wasMoving := m.isMoving()

		if isXAxis(iEvent.Code) {
			if m.activeX != iEvent.Code {
				// A new or reversed direction accelerates from the start
				m.pressX = t
			}
			m.activeX = iEvent.Code
			m.remainderX = 0
		} else if isYAxis(iEvent.Code) {
			if m.activeY != iEvent.Code {
				// A new or reversed direction accelerates from the start
				m.pressY = t
			}
			m.activeY = iEvent.Code
			m.remainderY = 0
		}

		m.activeKey = iEvent.Code

		if !wasMoving {
			m.lastTime = t
		}

		if mode == modePrecise {
			return nil
		}

		if initialPressStep == 0 {
			return nil
		}

		return []*evdev.InputEvent{
			{
				Type:  evdev.EV_REL,
				Code:  translation.code,
				Value: initialPressStep * translation.value,
			},
		}

	case evRepeat:
		if !m.isMoving() {
			return nil
		}
		if iEvent.Code != m.activeX && iEvent.Code != m.activeY {
			return nil
		}
		return m.step(mode, t)

	case evRelease:
		if iEvent.Code == m.activeX {
			m.activeX = 0
			m.remainderX = 0
		}
		if iEvent.Code == m.activeY {
			m.activeY = 0
			m.remainderY = 0
		}

		if iEvent.Code == m.activeKey {
			if m.activeX != 0 {
				m.activeKey = m.activeX
			} else if m.activeY != 0 {
				m.activeKey = m.activeY
			} else {
				m.activeKey = 0
			}
		}

		if !m.isMoving() {
			m.reset()
		}
		return nil
	}

	return nil
}
