package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"netease-music-mygo/internal/netease"
)

type multiService interface {
	Status(context.Context) (netease.MultiSnapshot, error)
	Create(context.Context, int64) (netease.MultiSnapshot, error)
	Queue(context.Context, string, string) (netease.MultiQueuePage, error)
	Operate(context.Context, string, netease.MultiCommand) (*netease.MultiPlayback, error)
	Join(context.Context, netease.MultiInvite) (netease.MultiSnapshot, error)
	Beat(context.Context, string) (netease.MultiSnapshot, error)
	Track(context.Context, int64) (netease.Track, error)
	Leave(context.Context, string) error
}

type multiPoll struct {
	snap     netease.MultiSnapshot
	err      error
	status   bool
	failures int
}

func multiEnded(err error) bool {
	var e *netease.TogetherError
	return errors.Is(err, netease.ErrMultiInactive) || errors.Is(err, netease.ErrMultiChanged) ||
		(errors.As(err, &e) && (e.Gone() || e.Code == 302))
}

func multiReason(err error) string {
	var e *netease.TogetherError
	switch {
	case err == nil:
		return ""
	case errors.As(err, &e):
		switch e.Code {
		case 301, 302:
			return "登录已失效，请重新扫码登录"
		case 488:
			return "房间已失效，请向好友索取新邀请"
		case 429:
			return "请求太频繁，请稍后再试"
		}
		msg := strings.TrimSpace(e.Message)
		if msg == "" || msg == "success" {
			msg = "服务没有确认操作，请重新同步"
		}
		if strings.Contains(msg, "://") || strings.ContainsAny(msg, "{}") {
			msg = "服务暂时无法确认操作，请稍后重试"
		}
		if r := []rune(msg); len(r) > 56 {
			msg = string(r[:56]) + "…"
		}
		if e.Code == 200 {
			return msg
		}
		return fmt.Sprintf("%s（%d）", msg, e.Code)
	case errors.Is(err, context.DeadlineExceeded):
		return "连接超时，请重试"
	}
	// Never echo a URL or an internal request body into a toast.
	text := err.Error()
	if len(text) > 210 || strings.Contains(text, "://") || strings.Contains(text, "{") || strings.Contains(text, "netease:") {
		return "暂时无法获取房间信息，请检查网络后重试"
	}
	return text
}

// One outstanding request at a time. Beat is the server's keepalive, in
// seconds, while Status refreshes members and also supplies playback when
// a long heartbeat would otherwise miss an early change.
type multiSchedule struct {
	beatAt, statusAt, last time.Time
	interval               time.Duration
	failures               int
	music                  *netease.MultiPlayback
	nearEnd                bool
}

func (s *multiSchedule) next(now time.Time) (time.Duration, bool) {
	if s.failures > 0 {
		backoff := time.Second * time.Duration(1<<min(s.failures, 5))
		return max(0, s.last.Add(backoff).Sub(now)), true
	}
	at, status := s.beatAt, false
	if s.statusAt.Before(at) {
		at, status = s.statusAt, true
	}
	if p := s.music; p != nil && p.Song > 0 && p.Duration > 0 && !s.nearEnd {
		edge := p.At.Add(p.Duration - p.Played + 100*time.Millisecond)
		if edge.Before(at) {
			at, status = edge, true
		}
	}
	// A delayed edge response or a rapidly changing room must not starve
	// the keepalive when the server's next beat is already due.
	if !s.beatAt.After(now) {
		at, status = s.beatAt, false
	}
	// Avoid duplicate status + heartbeat bursts, including just after join.
	if floor := s.last.Add(850 * time.Millisecond); at.Before(floor) {
		at = floor
	}
	return max(0, at.Sub(now)), status
}

func (s *multiSchedule) received(now time.Time, status bool, snap netease.MultiSnapshot, err error) {
	s.last = now
	if err != nil {
		s.failures++
		return
	}
	s.failures = 0
	if p := snap.Playback; p != nil {
		if newerMulti(s.music, p) {
			s.music = p
			s.nearEnd = p.Duration > 0 && p.Duration-p.Played < 200*time.Millisecond
		}
	}
	if snap.Beat > 0 {
		s.interval = snap.Beat
	}
	if status {
		refresh := 4 * time.Second
		if s.interval <= 3*time.Second {
			refresh = 10 * time.Second
		}
		s.statusAt = now.Add(refresh)
	} else {
		s.beatAt = now.Add(s.interval)
		if snap.Playback == nil {
			s.statusAt = now
		}
	}
}

func runMultiSync(ctx context.Context, c multiService, initial netease.MultiSnapshot, wake <-chan struct{}, apply func(multiPoll)) {
	now := time.Now()
	s := multiSchedule{interval: 5 * time.Second, beatAt: now, music: initial.Playback}
	s.received(now, true, initial, nil)
	for ctx.Err() == nil {
		delay, status := s.next(time.Now())
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
			status = true
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		var snap netease.MultiSnapshot
		var err error
		fallback := false
		if status {
			snap, err = c.Status(ctx)
			// A status query without data cannot invalidate a room that
			// already confirmed our membership. Ask that room directly.
			if errors.Is(err, netease.ErrMultiNoStatus) && ctx.Err() == nil {
				fallback, status = true, false
			}
		}
		if !status {
			snap, err = c.Beat(ctx, initial.RoomID)
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil && snap.RoomID != initial.RoomID {
			err = netease.ErrMultiChanged
		}
		s.received(time.Now(), status, snap, err)
		if fallback && err == nil {
			s.statusAt = s.last.Add(10 * time.Second)
		}
		apply(multiPoll{snap, err, status, s.failures})
		if multiEnded(err) {
			return
		}
	}
}

// Playback versions are scoped to the room. A newer sample may represent
// the very same song recommended twice, each with a different songBizId.
func newerMulti(prev, next *netease.MultiPlayback) bool {
	return next != nil && (prev == nil || (next.Version >= prev.Version && !next.At.Before(prev.At)))
}
func sameMultiTrack(prev, next *netease.MultiPlayback) bool {
	if prev == nil || next == nil || prev.Song != next.Song {
		return false
	}
	if prev.Occurrence != "" && next.Occurrence != "" {
		return prev.Occurrence == next.Occurrence
	}
	// Some snapshots omit the business ID. A new version near the start
	// after reaching the end is a repeat, not an old progress sample.
	return !(next.Version > prev.Version && next.Played < 2*time.Second && prev.Played > 5*time.Second)
}
