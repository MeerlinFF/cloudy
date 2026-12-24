package app

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"netease-music-mygo/internal/netease"
)

type multiActions struct {
	tab                 int
	queue               multiRoomQueue
	confirm             *multiConfirmation
	busy, issue, notice string
}

type multiRoomQueue struct {
	songs       []netease.MultiQueueItem
	next, issue string
	visited     map[string]bool
	at          time.Time
	cancel      context.CancelFunc
	dirty       bool
	gen         int
}

type multiConfirmation struct {
	cmd   netease.MultiCommand
	title string
}

type multiPicker struct {
	song            netease.Track
	query, issue    string
	recent, results []netease.Track
	searched        bool
	gen             int
	cancel          context.CancelFunc
}

var multiSearchSongs = netease.SearchSongsContext

func validMultiSong(song netease.Track) bool {
	return song.ID > 0 && song.ProgramID == 0 && song.LocalPath == ""
}

func (a *app) dismissMultiPicker() {
	if p := a.multi.picker; p != nil && p.cancel != nil {
		p.cancel()
	}
	a.multi.picker = nil
}

func (a *app) chooseMultiSong(seed *netease.Track) {
	m, t := &a.multi, &a.together
	if m.busy != "" || t.in || t.busy != "" || (m.room != nil && m.room.actions.busy != "") {
		return
	}
	if a.profile == nil {
		t.open = false
		a.openLogin()
		return
	}
	a.dismissMultiPicker()
	p := &multiPicker{}
	playlist := a.pl.Queue()
	if r := m.room; r != nil {
		playlist = r.before.Queue
		r.actions.confirm = nil
		r.actions.issue, r.actions.notice = "", ""
	} else {
		m.issue = ""
		if seed == nil {
			seed = a.pl.Current()
		}
	}
	if seed != nil && validMultiSong(*seed) {
		p.song = *seed
	}
	seen := map[int64]bool{}
	for _, song := range playlist {
		if validMultiSong(song) && !seen[song.ID] {
			seen[song.ID] = true
			p.recent = append(p.recent, song)
			if len(p.recent) == 50 {
				break
			}
		}
	}
	m.panel, m.picker, t.open = true, p, true
	a.redraw()
}

func (a *app) resetMultiSearch(p *multiPicker) {
	p.gen++
	if p.cancel != nil {
		p.cancel()
		p.cancel = nil
	}
	p.results, p.searched, p.issue = nil, false, ""
}

func (a *app) searchMulti(p *multiPicker) {
	query := strings.TrimSpace(p.query)
	if p != a.multi.picker || p.cancel != nil || query == "" || a.profile == nil || a.multi.busy != "" {
		return
	}
	if len([]rune(query)) > 120 {
		p.issue = "请缩短搜索关键词"
		return
	}
	a.resetMultiSearch(p)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	p.cancel = cancel
	gen, post, search := p.gen, a.multiPost(), multiSearchSongs
	go func() {
		defer cancel()
		songs, err := search(ctx, query, 30)
		post(func() {
			if a.quitting || a.multi.picker != p || p.gen != gen {
				return
			}
			p.cancel, p.searched = nil, true
			if err != nil {
				p.issue = "未能完成搜索，请稍后重试"
				return
			}
			for _, song := range songs {
				if validMultiSong(song) {
					p.results = append(p.results, song)
				}
			}
			if len(p.results) == 0 {
				p.issue = "没有找到可选的网易云歌曲"
			}
		})
	}()
	a.redraw()
}

func (a *app) submitMultiSong(p *multiPicker) {
	if p != a.multi.picker || !validMultiSong(p.song) || a.multi.busy != "" || a.profile == nil {
		return
	}
	if a.multi.room == nil {
		a.startMulti(false, p.song.ID)
		return
	}
	a.operateMulti(netease.MultiCommand{Kind: netease.MultiRecommend, Song: p.song.ID})
}

func (a *app) copyMultiInvitation() {
	r := a.multi.room
	if r == nil || a.profile == nil || a.multi.busy != "" {
		return
	}
	link := netease.MultiInvite{RoomID: r.id, Inviter: strconv.FormatInt(a.profile.UserID, 10)}.URL()
	x := &r.actions
	x.issue, x.notice = "", ""
	if link == "" || copyText(link) != nil {
		x.issue = "无法复制邀请，请重试"
		return
	}
	x.notice = "已复制多人邀请，可以发给好友"
	a.say("multi", x.notice)
}

func (a *app) loadMultiQueue(more bool) {
	r := a.multi.room
	if r == nil || r.service == nil || a.multi.busy != "" || r.ctx.Err() != nil {
		return
	}
	q := &r.actions.queue
	cursor := ""
	if more {
		if q.next == "" || q.cancel != nil {
			return
		}
		cursor = q.next
	}
	if q.cancel != nil {
		q.cancel()
	}
	q.gen++
	q.issue = ""
	q.dirty = false
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	q.cancel = cancel
	gen, post := q.gen, a.multiPost()
	go func() {
		defer cancel()
		page, err := r.service.Queue(ctx, r.id, cursor)
		post(func() {
			if a.multi.room != r || a.quitting || r.ctx.Err() != nil || gen != q.gen {
				return
			}
			q.cancel = nil
			if q.dirty && r.actions.tab == 1 && a.together.open && a.multi.busy == "" && r.actions.busy == "" {
				a.loadMultiQueue(false)
				return
			}
			q.at = time.Now()
			if err != nil {
				q.issue = multiReason(err)
				return
			}
			if cursor == "" {
				q.songs = nil
				q.visited = map[string]bool{}
			}
			q.visited[cursor] = true
			q.next = page.Next
			if q.next != "" && q.visited[q.next] {
				q.next = ""
				q.issue = "列表顺序已变化，请刷新"
			}
			seen := map[string]bool{}
			if r.music != nil {
				seen[r.music.Occurrence] = true
			}
			for _, s := range q.songs {
				seen[s.BizID] = true
			}
			for _, s := range page.Songs {
				if s.BizID != "" && !seen[s.BizID] {
					q.songs = append(q.songs, s)
					seen[s.BizID] = true
				}
			}
		})
	}()
	a.redraw()
}

// Sync updates only read-side state. The members, the track and its position
// must keep updating while a user is choosing a song or waiting for a command.
func (a *app) syncMultiActions(r *multiRoom, changed bool) {
	x, p := &r.actions, r.music
	if p == nil {
		return
	}
	if d := x.confirm; d != nil && ((d.cmd.Kind == netease.MultiNext && (d.cmd.BizID != p.Occurrence || d.cmd.Song != p.Song)) || (d.cmd.Kind == netease.MultiRemove && d.cmd.BizID == p.Occurrence)) {
		x.confirm = nil
		x.notice, x.issue = "", "房间已换歌，已取消本次操作"
	}
	q := &x.queue
	if changed && p.Occurrence != "" {
		for i, s := range q.songs {
			if s.BizID == p.Occurrence {
				q.songs = append(q.songs[:i], q.songs[i+1:]...)
				break
			}
		}
	}
	if q.cancel != nil && changed {
		q.dirty = true
	}
	if x.tab != 1 || x.busy != "" || x.confirm != nil || !a.together.open || a.multi.picker != nil || q.cancel != nil {
		return
	}
	if changed || (len(q.visited) <= 1 && time.Since(q.at) > 20*time.Second) {
		a.loadMultiQueue(false)
	}
}

func (a *app) askMultiNext() {
	r := a.multi.room
	if r == nil || r.reconnecting || r.actions.busy != "" || a.multi.busy != "" {
		return
	}
	p := r.music
	if p == nil || p.Song <= 0 || p.Occurrence == "" {
		r.actions.issue = "尚未取得当前播放编号，请重新同步"
		return
	}
	name := "当前歌曲"
	if tr := a.pl.Current(); tr != nil && tr.ID == p.Song {
		name = tr.Name
	}
	r.actions.confirm = &multiConfirmation{title: name, cmd: netease.MultiCommand{Kind: netease.MultiNext, Song: p.Song, BizID: p.Occurrence}}
	r.actions.issue, r.actions.notice = "", ""
	a.redraw()
}

func (a *app) queueMultiAction(item netease.MultiQueueItem, remove bool) {
	r := a.multi.room
	if r == nil || a.profile == nil || r.actions.busy != "" || r.reconnecting || a.multi.busy != "" {
		return
	}
	cmd := netease.MultiCommand{Kind: netease.MultiUpvote, Song: item.Song, BizID: item.BizID, Cursor: item.Cursor}
	if remove {
		if item.By <= 0 || item.By != a.profile.UserID {
			return
		}
		cmd.Kind = netease.MultiRemove
		r.actions.confirm = &multiConfirmation{cmd: cmd, title: item.Title}
		r.actions.issue, r.actions.notice = "", ""
		a.redraw()
	} else if !item.Upvoted {
		a.operateMulti(cmd)
	}
}

func (a *app) operateMulti(cmd netease.MultiCommand) {
	r := a.multi.room
	if r == nil || r.service == nil || r.ctx.Err() != nil || a.profile == nil || a.multi.busy != "" || r.reconnecting {
		return
	}
	x := &r.actions
	if x.busy != "" {
		return
	}
	var success string
	switch cmd.Kind {
	case netease.MultiRecommend:
		p := a.multi.picker
		if p == nil || !validMultiSong(p.song) || p.song.ID != cmd.Song {
			return
		}
		x.busy, success = "正在推歌…", "已推歌，可在待播列表查看"
	case netease.MultiNext, netease.MultiRemove:
		if x.confirm == nil || x.confirm.cmd != cmd {
			return
		}
		if cmd.Kind == netease.MultiNext {
			if r.music == nil || cmd.BizID != r.music.Occurrence || cmd.Song != r.music.Song {
				return
			}
			x.busy, success = "正在请求切歌…", "房间已接受切歌请求"
		} else {
			x.busy, success = "正在撤回…", "已撤回这次推荐"
		}
	case netease.MultiUpvote:
		x.busy, success = "正在顶歌…", "已顶歌，顺序由房间更新"
	default:
		return
	}
	x.confirm, x.notice, x.issue = nil, "", ""
	ctx, cancel := context.WithTimeout(r.ctx, 24*time.Second)
	post := a.multiPost()
	picker := a.multi.picker
	go func() {
		defer cancel()
		after, err := r.service.Operate(ctx, r.id, cmd)
		post(func() {
			if a.multi.room != r || a.quitting || r.ctx.Err() != nil {
				return
			}
			if err != nil {
				if multiEnded(err) && !errors.Is(err, netease.ErrMultiChanged) {
					a.finishMulti(multiReason(err))
					return
				}
				x.issue = multiReason(err)
				if !a.together.open {
					a.say("multi", x.issue)
				}
			} else {
				if cmd.Kind == netease.MultiRecommend {
					if picker == a.multi.picker {
						a.dismissMultiPicker()
					}
					x.tab = 1
				}
				if after != nil {
					a.applyMulti(r, multiPoll{snap: netease.MultiSnapshot{RoomID: r.id, Playback: after}})
				}
				x.notice = success
				a.say("multi", success)
			}
			x.busy = ""
			if x.tab == 1 && a.together.open {
				a.loadMultiQueue(false)
			}
			select {
			case r.wake <- struct{}{}:
			default:
			}
		})
	}()
	a.redraw()
}
