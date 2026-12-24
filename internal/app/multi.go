package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
)

type multiState struct {
	picker            *multiPicker
	dispatch          func(func()) // injectable UI event queue for the integration tests
	panel             bool
	link, busy, issue string
	request           context.CancelFunc
	gen               int
	room              *multiRoom
}

type multiRoom struct {
	actions                             multiActions
	roomType                            int
	ctx                                 context.Context
	stop                                context.CancelFunc
	service                             multiService
	id                                  string
	wake                                chan struct{}
	before                              player.Session
	mode                                player.PlayMode
	resume                              resumeSource
	hadQueue                            bool
	owner                               int64
	members                             []netease.MultiMember
	count                               int
	music                               *netease.MultiPlayback
	load                                context.CancelFunc
	selection                           int
	paused, reconnecting, lost, pending bool
	retryAt, lastWake                   time.Time
	problem                             string
}

var multiBackend = func(id int64) multiService { return netease.NewMultiClient(id) }

func (a *app) multiPost() func(func()) {
	if a.multi.dispatch != nil {
		return a.multi.dispatch
	}
	return a.post
}

func (a *app) openMulti() {
	if a.together.in {
		a.openTogether(nil)
		return
	}
	m := &a.multi
	if !a.together.open && m.busy == "" {
		a.dismissMultiPicker()
		if m.room != nil {
			m.room.actions.confirm = nil
			if m.room.actions.tab == 1 {
				a.loadMultiQueue(false)
			}
		}
	}
	m.panel = true
	a.together.open = true
	a.redraw()
}

// Opening a link is voluntary. A status lookup can reattach an existing
// phone room but must never ACK a new one. Only Paste reads the clipboard.
func (a *app) multiJoin(restore bool) {
	a.startMulti(restore, 0)
}

func (a *app) startMulti(restore bool, starting int64) {
	m, t := &a.multi, &a.together
	if a.profile == nil {
		t.open = false
		a.openLogin()
		return
	}
	if m.room != nil || m.busy != "" || t.in || t.busy != "" {
		return
	}
	m.panel = true
	text := strings.TrimSpace(m.link)
	if !restore && starting == 0 && text == "" {
		m.issue = "请粘贴好友发来的多人邀请"
		return
	}
	m.issue = ""
	m.busy = "正在加入…"
	if restore {
		m.busy = "正在查找当前房间…"
	} else if starting > 0 {
		m.busy = "正在创建好友房…"
	}
	m.gen++
	gen := m.gen
	client := multiBackend(a.profile.UserID)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	m.request = cancel
	post := a.multiPost()
	go func() {
		defer cancel()
		var snap netease.MultiSnapshot
		var err error
		if restore {
			snap, err = client.Status(ctx)
		} else if starting > 0 {
			snap, err = client.Create(ctx, starting)
		} else {
			var full string
			full, err = netease.ResolveTogetherURL(ctx, text)
			if err == nil {
				var invite netease.MultiInvite
				invite, err = netease.ParseMultiInvite(full)
				if err == nil {
					snap, err = client.Join(ctx, invite)
				}
			}
		}
		post(func() {
			if a.quitting || m.gen != gen {
				return
			}
			m.request = nil
			m.busy = ""
			if err != nil {
				m.issue = multiReason(err)
				if !t.open {
					a.say("multi", m.issue)
				}
				return
			}
			a.enterMulti(client, snap)
			if starting > 0 && m.room != nil {
				a.say("multi", "好友房已创建，可以复制邀请了")
			}
		})
	}()
	a.redraw()
}

func (a *app) enterMulti(client multiService, snap netease.MultiSnapshot) {
	if a.profile == nil || a.together.in || a.multi.room != nil || snap.RoomID == "" {
		return
	}
	a.requestPlay() // invalidate outstanding personal play requests
	a.saveSession()
	ctx, cancel := context.WithCancel(context.Background())
	r := &multiRoom{ctx: ctx, stop: cancel, id: snap.RoomID, service: client, wake: make(chan struct{}, 1)}
	r.before, r.hadQueue = a.pl.Session()
	r.mode = a.pl.Mode()
	r.resume = resumeSource{ID: a.resume.from, Songs: a.resume.songs}
	m := &a.multi
	a.dismissMultiPicker()
	m.room, m.panel, m.link, m.issue = r, true, "", ""
	t := &a.together
	t.clip, t.link, t.pasting = "", "", false
	a.pl.Room = &player.RoomControl{
		Toggle:  a.toggleMulti,
		Blocked: func() { a.say("multi", "请在多人面板中推歌或请求切歌") },
		Position: func(id int64) time.Duration {
			if p := r.music; p != nil && p.Song == id {
				return p.Position(time.Now())
			}
			return 0
		},
	}
	a.pl.RoomClear()
	a.applyMulti(r, multiPoll{snap: snap, status: true})
	a.say("multi", "已加入多人一起听")
	a.beginMultiPolling(r, snap)
}

func (a *app) beginMultiPolling(r *multiRoom, snap netease.MultiSnapshot) {
	ctx := r.ctx
	post := a.multiPost()
	go runMultiSync(ctx, r.service, snap, r.wake, func(v multiPoll) {
		post(func() {
			if ctx.Err() == nil && !a.quitting {
				a.applyMulti(r, v)
			}
		})
	})
}

func (a *app) applyMulti(r *multiRoom, v multiPoll) {
	if a.multi.room != r || (a.multi.busy != "" && !multiEnded(v.err)) {
		return
	}
	if v.err != nil {
		if multiEnded(v.err) {
			msg := "多人房间已结束"
			if !errors.Is(v.err, netease.ErrMultiInactive) {
				msg = multiReason(v.err)
			}
			a.finishMulti(msg)
			return
		}
		r.reconnecting = true
		if v.failures >= 2 {
			r.lost = true
			a.pl.RoomAlign(false, 0)
		}
		return
	}
	s := v.snap
	if s.RoomID != r.id {
		return
	}
	if s.MembersKnown {
		r.members = s.Members
	}
	if s.MembersKnown || s.Online > 0 {
		r.count = s.Online
	}
	if s.Owner != 0 {
		r.owner = s.Owner
	}
	if s.RoomType != 0 {
		r.roomType = s.RoomType
	}
	p := s.Playback
	if !newerMulti(r.music, p) {
		return
	}
	r.reconnecting, r.lost = false, false
	changed := !sameMultiTrack(r.music, p)
	refreshQueue := changed || r.music.Waiting != p.Waiting
	r.music = p
	a.syncMultiActions(r, refreshQueue)
	if changed {
		if r.load != nil {
			r.load()
			r.load = nil
		}
		r.selection++
		r.pending, r.problem = false, ""
		r.retryAt = time.Time{}
		if a.pl.Current() != nil {
			a.pl.RoomClear()
		}
	}
	if p.Song <= 0 {
		return
	}
	if a.pl.Current() == nil {
		if !r.pending && !time.Now().Before(r.retryAt) {
			a.loadMultiSong(r)
		}
		return
	}
	if r.paused || a.pl.Err() != "" {
		return
	}
	// Avoid restarting a finished track before the next poll.
	if p.Duration > 0 && p.Position(time.Now()) >= p.Duration-250*time.Millisecond {
		return
	}
	tolerance := 500 * time.Millisecond
	if p.Force {
		tolerance = 120 * time.Millisecond
	}
	a.pl.RoomAlign(true, tolerance)
}

func (a *app) loadMultiSong(r *multiRoom) {
	song := r.music.Song
	r.selection++
	selected := r.selection
	r.pending = true
	r.problem = ""
	ctx, cancel := context.WithTimeout(r.ctx, 12*time.Second)
	r.load = cancel
	post := a.multiPost()
	go func() {
		defer cancel()
		track, err := r.service.Track(ctx, song)
		post(func() {
			if r != a.multi.room || selected != r.selection || r.ctx.Err() != nil || a.quitting {
				return
			}
			r.pending, r.load = false, nil
			if err != nil || track.ID != song {
				r.problem = "暂时无法读取歌曲，稍后重试"
				r.retryAt = time.Now().Add(15 * time.Second)
				return
			}
			a.pl.RoomTrack(track, !r.paused && !r.lost)
		})
	}()
}

func (a *app) toggleMulti() {
	r := a.multi.room
	if r == nil || a.multi.busy != "" {
		return
	}
	if !r.paused {
		r.paused = true
		a.pl.RoomAlign(false, 0)
		a.say("multi", "本机已暂停，房间继续播放")
	} else {
		r.paused = false
		a.refreshMulti()
	}
	a.redraw()
}

func (a *app) refreshMulti() {
	r := a.multi.room
	if r == nil || a.multi.busy != "" {
		return
	}
	if !r.lost && !r.paused && a.pl.Err() == "" {
		a.pl.RoomAlign(true, 200*time.Millisecond)
	}
	// Throttle network requests, never a local resume.
	if time.Since(r.lastWake) < time.Second {
		return
	}
	r.lastWake = time.Now()
	a.multi.issue = ""
	r.actions.issue, r.actions.notice = "", ""
	if a.pl.Err() != "" {
		a.pl.RoomClear()
	}
	r.retryAt = time.Time{}
	select {
	case r.wake <- struct{}{}:
	default:
	}
	a.redraw()
}

// A failed exit must remain visible: closing the panel never leaves, and
// detaching locally is a distinct choice from leaving on the server.
func (a *app) leaveMulti() {
	m := &a.multi
	r := m.room
	if r == nil || m.busy != "" || r.actions.busy != "" {
		return
	}
	m.busy, m.issue = "正在退出…", ""
	ctx, cancel := context.WithTimeout(r.ctx, 9*time.Second)
	post := a.multiPost()
	go func() {
		defer cancel()
		err := r.service.Leave(ctx, r.id)
		post(func() {
			if a.multi.room != r || a.quitting {
				return
			}
			m.busy = ""
			if err == nil || multiEnded(err) {
				a.finishMulti("已退出多人房间")
				return
			}
			m.issue = "退出未确认，" + multiReason(err)
			if !a.together.open {
				a.say("multi", "退出未确认，请打开多人面板重试")
			}
			a.refreshAfterFailedExit(r)
		})
	}()
	a.redraw()
}

func (a *app) refreshAfterFailedExit(r *multiRoom) {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (a *app) stopMultiWork() {
	m := &a.multi
	a.dismissMultiPicker()
	if m.request != nil {
		m.request()
	}
	if r := m.room; r != nil {
		r.stop()
	}
}

func (a *app) finishMulti(note string) {
	m := &a.multi
	a.dismissMultiPicker()
	if m.request != nil {
		m.request()
	}
	if r := m.room; r != nil {
		r.stop()
		r.selection++
		a.requestPlay() // no queued play request may replace the restored session
		a.pl.RoomClear()
		a.pl.Room = nil
		if r.hadQueue && a.pl.Restore(r.before) {
			a.resume.from, a.resume.songs, a.resume.gen = r.resume.ID, r.resume.Songs, a.pl.RadioGeneration()
			if r.before.Radio != "" && a.pl.Current() != nil {
				a.pl.AttachRadio(r.before.Radio, a.radioFeed(r.before.Radio))
			}
		} else {
			a.pl.SetMode(r.mode)
		}
		a.together.open = false
	}
	*m = multiState{gen: m.gen + 1, dispatch: m.dispatch}
	if note != "" {
		a.say("multi", note)
	}
}

func (a *app) multiStatus() string {
	r := a.multi.room
	switch {
	case r == nil:
		return "未加入"
	case r.reconnecting:
		return "连接中断，正在重连"
	case r.paused:
		return "仅本机暂停"
	case r.problem != "":
		return r.problem
	case r.music == nil || r.music.Song == 0:
		return "等待房间播放"
	case r.pending || a.pl.Loading():
		return "正在同步…"
	case a.pl.Err() != "":
		return a.pl.Err()
	case !a.pl.Playing():
		return "等待下一首"
	}
	return "跟听中"
}

func (r *multiRoom) online() string {
	if r.count == 0 {
		return "正在获取成员"
	}
	return fmt.Sprintf("%d 人在线", r.count)
}
