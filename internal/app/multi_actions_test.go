package app

import (
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
)

func stageThreeSongs() []netease.Track {
	var out []netease.Track
	for i, name := range []string{"海边散步", "风吹过的街角", "周末日记", "黄昏站台", "星光漫游", "一个很长很长很长很长很长的名字用来测试截断"} {
		out = append(out, netease.Track{ID: int64(101 + i), Name: name, Artists: []netease.Artist{{Name: "云朵电台"}}, Duration: 218000})
	}
	return out
}

func stageThreeQueue() []netease.MultiQueueItem {
	var out []netease.MultiQueueItem
	for i, s := range stageThreeSongs() {
		item := netease.MultiQueueItem{Song: s.ID, Title: s.Name, Artist: s.ArtistNames(), BizID: fmt.Sprint(210 + i), By: 2, Nickname: "深海电台"}
		if i == 0 {
			item.By = 1
			item.Nickname = "云朵"
		}
		if i == 1 {
			item.Votes = 3
			item.Upvoted = true
		}
		out = append(out, item)
	}
	return out
}

// The headset entry leads all the way from a catalog search to a private
// room. Only explicit clicks can copy its link or alter the shared queue.
func TestMultiStageThreeFlow(t *testing.T) {
	a := newTestApp()
	songs := stageThreeSongs()
	var ops []netease.MultiCommand
	var creates int
	c := &simulatedMulti{}
	c.create = func(ctx context.Context, song int64) (netease.MultiSnapshot, error) {
		if song != 101 {
			return netease.MultiSnapshot{}, fmt.Errorf("wrong first song")
		}
		creates++
		s := sampleMulti()
		s.Owner, s.RoomType = 1, 1
		return s, nil
	}
	c.queue = func(ctx context.Context, room, cursor string) (netease.MultiQueuePage, error) {
		if room != "sample" {
			return netease.MultiQueuePage{}, errors.New("wrong room")
		}
		rows := stageThreeQueue()
		// The same song occurs twice, under different business IDs. The first
		// entry is playing now, the second is a separate request.
		now := rows[0]
		now.BizID = "999"
		if cursor == "next" {
			return netease.MultiQueuePage{Songs: rows[:2]}, nil
		}
		if cursor != "" {
			return netease.MultiQueuePage{}, errors.New("bad page")
		}
		return netease.MultiQueuePage{Songs: []netease.MultiQueueItem{now, rows[0]}, Next: "next"}, nil
	}
	c.operate = func(ctx context.Context, room string, cmd netease.MultiCommand) (*netease.MultiPlayback, error) {
		ops = append(ops, cmd)
		if cmd.Kind == netease.MultiNext {
			return nil, errors.New("房间未允许切歌")
		}
		return nil, nil
	}
	pump := testMultiApp(t, a, c)
	oldSearch, oldCopy := multiSearchSongs, copyText
	var link string
	t.Cleanup(func() { multiSearchSongs, copyText = oldSearch, oldCopy })
	copyText = func(s string) error { link = s; return nil }
	multiSearchSongs = func(_ context.Context, q string, limit int) ([]netease.Track, error) {
		if q != "海边" {
			return nil, errors.New("unexpected search")
		}
		return append([]netease.Track{{ID: 88, ProgramID: 4}, {ID: 90, LocalPath: "local.mp3"}}, songs...), nil
	}
	tt := ui.NewTester(a.view, 880, 580)
	settle(tt)
	click := func(label string) {
		t.Helper()
		if e := tt.Click(label); e != nil {
			t.Fatal(label, e)
		}
		settle(tt)
	}
	click("多人一起听")
	click("选歌建房")
	if a.multi.picker == nil || a.multi.picker.song.ID != 0 {
		t.Fatal("no picker")
	}
	search := func() {
		t.Helper()
		p := a.multi.picker
		click("搜索房间歌曲")
		tt.Type("海边")
		settle(tt)
		if p.query != "海边" {
			t.Fatalf("input: %q", p.query)
		}
		if a.multi.room == nil {
			click("搜索候选歌曲")
		} else {
			tt.Key(0, ui.KeyEnter)
			settle(tt)
		}
		if p.cancel == nil {
			t.Fatalf("search not submitted %q %s", p.query, p.issue)
		}
		pump()
		settle(tt)
		if len(p.results) != len(songs) {
			t.Fatal("wrong results", p.issue)
		}
		click("选择 海边散步")
		if p.song.ID != 101 {
			t.Fatal("no selection")
		}
	}
	search()
	click("创建好友房")
	pump()
	settle(tt)
	r := a.multi.room
	if r == nil || r.owner != 1 || a.multi.picker != nil || creates != 1 || link != "" {
		t.Fatal("creation failed or invited automatically", a.multi.issue)
	}
	r.music = &netease.MultiPlayback{Song: 101, Occurrence: "999", At: time.Now(), Version: 1}
	click("复制邀请")
	if inv, e := netease.ParseMultiInvite(link); e != nil || inv.RoomID != "sample" || inv.Inviter != "1" {
		t.Fatal("wrong share URL")
	}
	click("推歌")
	search()
	click("确认推歌")
	pump()
	pump()
	settle(tt)
	x := &r.actions
	if x.tab != 1 || len(ops) != 1 || ops[0].Kind != netease.MultiRecommend || ops[0].Song != 101 || len(x.queue.songs) != 1 || x.queue.songs[0].BizID != "210" {
		t.Fatal("queue after push", ops, x.queue.songs)
	}
	click("加载更多")
	pump()
	settle(tt)
	if len(x.queue.songs) != 2 || x.queue.next != "" {
		t.Fatal("paging", x.queue.songs)
	}
	click("顶歌")
	pump()
	pump()
	settle(tt)
	if len(ops) != 2 || ops[1].Kind != netease.MultiUpvote || ops[1].BizID != "210" {
		t.Fatal(ops)
	}
	click("撤回")
	click("取消")
	if len(ops) != 2 {
		t.Fatal("cancel wrote")
	}
	click("撤回")
	click("确认撤回")
	pump()
	pump()
	settle(tt)
	if len(ops) != 3 || ops[2].Kind != netease.MultiRemove || ops[2].BizID != "210" {
		t.Fatal(ops)
	}
	click("在线成员")
	click("待播列表")
	pump()
	settle(tt)
	click("在线成员")
	click("请求切歌")
	click("确认切歌")
	pump()
	settle(tt)
	if len(ops) != 4 || ops[3].Kind != netease.MultiNext || ops[3].BizID != "999" || x.issue == "" || a.multi.room != r || r.music.Song != 101 {
		t.Fatal("skip denial must keep room", ops, x.issue)
	}
	click("退出房间")
	pump()
	if a.multi.room != nil || a.pl.Room != nil {
		t.Fatal("room still attached")
	}
}

// The song under a right click remains selected for both creation and push.
func TestMultiMenuActions(t *testing.T) {
	a := editTestApp()
	c := &simulatedMulti{}
	pump := testMultiApp(t, a, c)
	tt := ui.NewTester(a.view, 1200, 800)
	settle(tt)
	if e := tt.RightClick("宝船"); e != nil {
		t.Fatal(e)
	}
	settle(tt)
	if e := chooseItem(tt, "一起听…", "用这首歌开多人房…"); e != nil {
		t.Fatal(e)
	}
	settle(tt)
	if p := a.multi.picker; p == nil || p.song.ID != 2 || a.multi.busy != "" {
		t.Fatal("context song not captured")
	}
	a.dismissMultiPicker()
	a.multiJoin(true)
	pump()
	a.together.open = false
	settle(tt)
	settle(tt)
	if e := tt.RightClick("一张相片"); e != nil {
		t.Fatal(e)
	}
	settle(tt)
	if e := chooseItem(tt, "推到多人房间…"); e != nil {
		t.Fatal(e)
	}
	settle(tt)
	if p := a.multi.picker; p == nil || p.song.ID != 1 || a.multi.room.actions.busy != "" {
		t.Fatal("no preselected room song")
	}
}

// A changed business ID invalidates confirmation, and late replies after
// sign-out cannot revive the room or replace the restored player.
func TestMultiActionLifetime(t *testing.T) {
	a := newTestApp()
	wait := make(chan struct{})
	c := &simulatedMulti{}
	c.operate = func(ctx context.Context, _ string, _ netease.MultiCommand) (*netease.MultiPlayback, error) {
		<-wait
		return &netease.MultiPlayback{At: time.Now(), Version: 9, Song: 200}, nil
	}
	pump := testMultiApp(t, a, c)
	a.multiJoin(true)
	pump()
	r := a.multi.room
	now := time.Now()
	r.music = &netease.MultiPlayback{At: now, Version: 1, Occurrence: "222", Song: 101}
	a.askMultiNext()
	old := r.actions.confirm.cmd
	// Track switched under the dialog. Neither the old click nor a now
	// unconfirmed click on the next song may perform a skip.
	r.music = &netease.MultiPlayback{At: now, Version: 2, Occurrence: "223", Song: 101}
	a.syncMultiActions(r, true)
	a.operateMulti(old)
	if r.actions.confirm != nil || r.actions.busy != "" || r.actions.issue == "" {
		t.Fatal("stale confirmation")
	}
	a.queueMultiAction(stageThreeQueue()[1], true)
	if r.actions.confirm != nil {
		t.Fatal("another listener's song")
	}
	a.askMultiNext()
	a.operateMulti(r.actions.confirm.cmd)
	if r.actions.busy == "" {
		t.Fatal("skip not started")
	}
	a.leaveMulti()
	if a.multi.busy != "" {
		t.Fatal("competing writes")
	}
	a.finishMulti("")
	close(wait)
	pump()
	if a.multi.room != nil || a.pl.Room != nil || a.pl.Current() != nil {
		t.Fatal("late write restored room")
	}
}

// A search completing after a login change cannot fill the new picker.
func TestMultiSearchDiscardsOldAccount(t *testing.T) {
	a := newTestApp()
	pump := testMultiApp(t, a, &simulatedMulti{})
	old := multiSearchSongs
	defer func() { multiSearchSongs = old }()
	multiSearchSongs = func(ctx context.Context, s string, n int) ([]netease.Track, error) {
		<-ctx.Done()
		return stageThreeSongs(), nil
	}
	a.chooseMultiSong(nil)
	p := a.multi.picker
	p.query = "first"
	a.searchMulti(p)
	a.finishMulti("")
	a.chooseMultiSong(nil)
	pump()
	if len(a.multi.picker.results) > 0 || p == a.multi.picker {
		t.Fatal("old search arrived")
	}
}

// An accepted skip uses the actual server snapshot, even if the same song
// repeats. A delayed poll may never undo the change or unpause this machine.
func TestMultiSkipAccepted(t *testing.T) {
	a, loads := togetherLoadingApp(t)
	c := &simulatedMulti{track: make(chan int64, 1), release: make(chan netease.Track, 1)}
	next := &netease.MultiPlayback{Song: 2, Occurrence: "902", Version: 8, At: time.Now().Add(time.Minute), Duration: 10 * time.Second, Played: time.Second}
	c.operate = func(_ context.Context, room string, cmd netease.MultiCommand) (*netease.MultiPlayback, error) {
		if room != "sample" || cmd.Kind != netease.MultiNext || cmd.Song != 2 || cmd.BizID != "901" {
			return nil, errors.New("incorrect skip target")
		}
		return next, nil
	}
	pump := testMultiApp(t, a, c)
	a.multiJoin(true)
	pump()
	a.toggleMulti()
	r := a.multi.room
	prev := &netease.MultiPlayback{Song: 2, Occurrence: "901", Version: 7, At: time.Now(), Duration: 10 * time.Second}
	r.music = prev
	a.askMultiNext()
	a.operateMulti(r.actions.confirm.cmd)
	pump()
	if r.music != next || !r.paused || r.actions.busy != "" {
		t.Fatal("accepted skip did not apply", r.actions.issue)
	}
	a.applyMulti(r, multiPoll{snap: netease.MultiSnapshot{RoomID: r.id, Playback: prev}})
	if r.music != next {
		t.Fatal("stale status reverted skip")
	}
	select {
	case id := <-c.track:
		if id != 2 {
			t.Fatal(id)
		}
	case <-time.After(time.Second):
		t.Fatal("no track lookup")
	}
	tr := loads.tracks[1]
	tr.Duration = 10000
	c.release <- tr
	pump()
	loads.settle(t, a, 1)
	if a.pl.Current() == nil || a.pl.Current().ID != 2 || a.pl.Playing() || !r.paused {
		t.Fatal("local pause lost")
	}
	a.finishMulti("")
	loads.settle(t, a, 1)
	if a.pl.Current() == nil || a.pl.Current().ID != 1 || a.pl.Playing() {
		t.Fatal("personal queue lost")
	}
}

// The server can switch songs while a page is in flight. Discard that page,
// then show fresh entries only once, even when a cursor comes back in a loop.
func TestMultiRefreshQueueDuringSwitch(t *testing.T) {
	a := newTestApp()
	c := &simulatedMulti{}
	pump := testMultiApp(t, a, c)
	n := 0
	c.queue = func(_ context.Context, room, cursor string) (netease.MultiQueuePage, error) {
		n++
		i := min(n-1, 1)
		return netease.MultiQueuePage{Songs: []netease.MultiQueueItem{stageThreeQueue()[i]}, Next: "once"}, nil
	}
	a.multiJoin(true)
	pump()
	a.together.open = true
	r := a.multi.room
	r.actions.tab = 1
	a.loadMultiQueue(false)
	r.music = &netease.MultiPlayback{Song: 101, Occurrence: "210", At: time.Now()}
	a.syncMultiActions(r, true)
	pump()
	pump()
	q := &r.actions.queue
	if len(q.songs) != 1 || q.songs[0].BizID != "211" || n != 2 {
		t.Fatal("stale page", q.songs, n)
	}
	a.loadMultiQueue(true)
	pump()
	if len(q.songs) != 1 || q.next != "" || q.issue == "" {
		t.Fatal("cursor loop", q.next, q.songs)
	}
}

// Render both palettes, the compact window, normal use and recovery states.
func TestMultiStageThreeFrames(t *testing.T) {
	dir := os.Getenv("MULTI_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, scene := range []string{"create", "push", "queue", "queue-small", "skip", "remove", "empty", "problem"} {
		a := newTestApp()
		accentHome(a)
		a.profile = &netease.Profile{UserID: 1, Nickname: "云朵"}
		narrow := scene == "create" || scene == "queue-small" || scene == "problem"
		w, h := 1180, 780
		if narrow {
			w, h = 880, 580
			a.settings.opaque = true
		}
		songs := stageThreeSongs()
		a.pl.Cue(songs)
		a.pl.Hold(30 * time.Second)
		snap := sampleMulti()
		r := &multiRoom{id: snap.RoomID, members: snap.Members, owner: 2, count: 5, roomType: 1,
			music: &netease.MultiPlayback{Song: 101, Occurrence: "999", RecommendedBy: 2, Waiting: 6}}
		if scene != "create" {
			a.multi.room = r
		}
		x := &r.actions
		x.queue.at = time.Now()
		x.queue.songs = stageThreeQueue()
		tt := ui.NewTester(a.view, w, h)
		tt.SetDark(scene == "queue" || scene == "push" || scene == "skip")
		settle(tt)
		a.multi.panel, a.together.open = true, true
		switch scene {
		case "create", "push":
			a.chooseMultiSong(&songs[1])
			p := a.multi.picker
			p.searched, p.query, p.results = true, "云朵", songs
		case "skip":
			a.askMultiNext()
		case "remove":
			a.queueMultiAction(x.queue.songs[0], true)
		default:
			x.tab = 1
			if scene == "empty" {
				x.queue.songs = nil
			}
			if strings.HasPrefix(scene, "queue") {
				x.queue.songs[2].Title = songs[5].Name
			}
			if scene == "problem" {
				a.multi.issue = "退出未确认，请稍后重试。网络恢复后可以重新同步房间并再次尝试退出。如果仅断开本机，手机端仍可能继续播放。"
			}
		}
		settle(tt)
		settle(tt)
		f, e := os.Create(filepath.Join(dir, scene+".png"))
		if e != nil {
			t.Fatal(e)
		}
		if e = png.Encode(f, tt.Image()); e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
}
