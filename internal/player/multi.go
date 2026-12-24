package player

import (
	"time"

	"netease-music-mygo/internal/netease"
)

// The standalone edition stays out of the listener's Windows media keys
// and has a different namespace for cleaning up interrupted downloads.
var publishMedia = true

func UseSeparateInstance() {
	publishMedia = false
	streamSpools = "cloudy-multi-p2-stream-*.part"
}

// RoomControl belongs to a multi-listen session, never to two-person mode.
// Keeping these decisions here also covers shortcuts, mini player and tray.
type RoomControl struct {
	Toggle   func()
	Blocked  func()
	Position func(songID int64) time.Duration
}

func (p *Player) roomBlocked() bool {
	if p.Room == nil {
		return false
	}
	if p.Room.Blocked != nil {
		p.Room.Blocked()
	}
	return true
}

// RoomClear cancels a pending load and silences the previous song while
// the next one's metadata is being resolved.
func (p *Player) RoomClear() {
	if p.Room != nil {
		p.clear()
		p.shuffle = false
		p.repeat = RepeatOff
	}
}

// RoomTrack keeps only the current occurrence in the decoder. The server
// chooses what follows, also when consecutive entries have the same song ID.
func (p *Player) RoomTrack(tr netease.Track, play bool) {
	if p.Room == nil || tr.ID <= 0 {
		return
	}
	p.endRadio()
	p.queue = []netease.Track{tr}
	p.order = []int{0}
	p.repeat, p.shuffle = RepeatOff, false
	p.choice++
	p.loadSkipping(0, 0, play, p.Room.Position(tr.ID), 1)
}

// RoomAlign never starts an unavailable song again on a heartbeat. A manual
// retry is a new load. The ordinary player still owns decoding and rights.
func (p *Player) RoomAlign(play bool, tolerance time.Duration) {
	if p.Room == nil || p.track == nil || p.err != "" {
		return
	}
	if !play {
		if p.out == nil && !p.loading {
			p.playing = false
			p.sync()
			return
		}
		if p.playing {
			p.togglePlay()
		}
		return
	}
	if p.out != nil {
		pos := p.Room.Position(p.track.ID)
		if !p.playing || (p.Position()-pos).Abs() > tolerance {
			p.seek(pos)
		}
	}
	if !p.playing && p.out != nil {
		// The target is an explicit room position. Never restart an
		// almost-finished song as the personal play button would.
		p.resume(false)
	} else if !p.playing && p.loading {
		p.togglePlay()
	}
}
