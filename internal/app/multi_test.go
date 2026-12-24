package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
	"netease-music-mygo/internal/player"
)

func sampleMulti() netease.MultiSnapshot {
	return netease.MultiSnapshot{RoomID: "sample", Owner: 2, Online: 5, MembersKnown: true, Members: []netease.MultiMember{
		{ID: 2, Nickname: "深海电台"}, {ID: 1, Nickname: "云朵"}, {ID: 3, Nickname: "夜行列车"}, {ID: 4, Nickname: "九月的风"}, {ID: 5, Nickname: "听歌的猫"},
	}}
}

type simulatedMulti struct {
	create  func(context.Context, int64) (netease.MultiSnapshot, error)
	operate func(context.Context, string, netease.MultiCommand) (*netease.MultiPlayback, error)
	queue   func(context.Context, string, string) (netease.MultiQueuePage, error)
	join    chan struct{}
	leave   chan error
	track   chan int64
	release chan netease.Track
}

func (c *simulatedMulti) Create(ctx context.Context, id int64) (netease.MultiSnapshot, error) {
	if c.create == nil {
		return netease.MultiSnapshot{}, errors.New("unexpected creation")
	}
	return c.create(ctx, id)
}
func (c *simulatedMulti) Queue(ctx context.Context, room, cursor string) (netease.MultiQueuePage, error) {
	if c.queue == nil {
		return netease.MultiQueuePage{}, errors.New("unexpected queue")
	}
	return c.queue(ctx, room, cursor)
}
func (c *simulatedMulti) Operate(ctx context.Context, room string, cmd netease.MultiCommand) (*netease.MultiPlayback, error) {
	if c.operate == nil {
		return nil, errors.New("unexpected write")
	}
	return c.operate(ctx, room, cmd)
}

func (c *simulatedMulti) Status(ctx context.Context) (netease.MultiSnapshot, error) {
	// The timed status request belongs to Restore. Hold automatic polling
	// until the test closes this room so it can't race the UI assertions.
	if _, timed := ctx.Deadline(); !timed {
		<-ctx.Done()
		return netease.MultiSnapshot{}, ctx.Err()
	}
	return sampleMulti(), nil
}
func (c *simulatedMulti) Join(ctx context.Context, i netease.MultiInvite) (netease.MultiSnapshot, error) {
	if i.RoomID != "sample" || i.Inviter != "2" {
		return netease.MultiSnapshot{}, fmt.Errorf("wrong invite")
	}
	if c.join != nil {
		<-c.join
	}
	return sampleMulti(), nil
}
func (c *simulatedMulti) Track(ctx context.Context, id int64) (netease.Track, error) {
	c.track <- id
	if c.release != nil {
		return <-c.release, nil
	}
	return netease.Track{}, fmt.Errorf("no audio")
}
func (c *simulatedMulti) Beat(ctx context.Context, id string) (netease.MultiSnapshot, error) {
	<-ctx.Done()
	return netease.MultiSnapshot{}, ctx.Err()
}
func (c *simulatedMulti) Leave(ctx context.Context, id string) error {
	if c.leave != nil {
		return <-c.leave
	}
	return nil
}

const testMultiLink = "https://st.music.163.com/listen-together/multishare/index.html?roomId=sample&inviterUid=2&isFLT=false"

func testMultiApp(t *testing.T, a *app, svc *simulatedMulti) func() {
	t.Helper()
	a.settings = defaultSettings()
	a.together = togetherState{}
	a.profile = &netease.Profile{UserID: 1, Nickname: "云朵"}
	a.multi.link = testMultiLink
	q := make(chan func(), 24)
	a.multi.dispatch = func(fn func()) { q <- fn }
	oldBackend, oldPath := multiBackend, sessionPath
	dir := t.TempDir()
	sessionPath = func() (string, error) { return filepath.Join(dir, "session.json"), nil }
	multiBackend = func(int64) multiService { return svc }
	t.Cleanup(func() {
		a.stopMultiWork()
		multiBackend, sessionPath = oldBackend, oldPath
	})
	return func() {
		t.Helper()
		select {
		case f := <-q:
			f()
		case <-time.After(5 * time.Second):
			t.Fatal("no UI event")
		}
	}
}

// A user can enter by the always-present headset button without first playing
// a song. Collapse, reopen and resume are local, exit needs confirmation.
func TestMultiPanelFlow(t *testing.T) {
	a := newTestApp()
	c := &simulatedMulti{leave: make(chan error, 2)}
	pump := testMultiApp(t, a, c)
	a.pl.SetMode(player.ModeLoop)
	tt := ui.NewTester(a.view, 1180, 780)
	settle(tt)
	click := func(label string) {
		t.Helper()
		if e := tt.Click(label); e != nil {
			t.Fatal(e)
		}
		settle(tt)
	}
	click("多人一起听")
	if !a.together.open || !a.multi.panel {
		t.Fatal("no group panel")
	}
	if !tt.HasText("已识别普通多人邀请，点击「加入房间」继续。") {
		t.Fatal("missing invite hint")
	}
	click("加入房间")
	pump()
	settle(tt)
	r := a.multi.room
	if r == nil || r.count != 5 || len(r.members) != 5 || a.together.in {
		t.Fatal("wrong room")
	}
	click("本机暂停")
	if !r.paused {
		t.Fatal("not locally paused")
	}
	click("收起")
	if a.multi.room != r || a.together.open {
		t.Fatal("collapsed into exit")
	}
	click("多人一起听 · 5 人在线")
	click("恢复跟听")
	if r.paused {
		t.Fatal("not resumed")
	}
	c.leave <- errors.New("offline")
	click("退出房间")
	pump()
	settle(tt)
	if a.multi.room != r || a.multi.issue == "" {
		t.Fatal("exit failure lost")
	}
	c.leave <- nil
	click("退出房间")
	pump()
	if a.multi.room != nil || a.pl.Room != nil || a.together.open || a.pl.Mode() != player.ModeLoop {
		t.Fatal("still in room")
	}
	settle(tt)
	settle(tt)
	click("多人一起听")
	click("恢复房间")
	pump()
	if a.multi.room == nil || a.multi.room.id != "sample" {
		t.Fatal("restore failed")
	}
}

// Late ACKs cannot take over a later account or launch playback after sign-out.
func TestMultiLateJoin(t *testing.T) {
	a := newTestApp()
	c := &simulatedMulti{join: make(chan struct{})}
	pump := testMultiApp(t, a, c)
	a.multiJoin(false)
	a.finishMulti("")
	a.profile = &netease.Profile{UserID: 3}
	close(c.join)
	pump()
	if a.multi.room != nil || a.multi.busy != "" || a.pl.Room != nil {
		t.Fatal("old join accepted")
	}
}

// An empty or expired room restores the old queue, order, mode and position
// paused, without persisting the temporary room to the personal session.
func TestMultiQueueRecovery(t *testing.T) {
	a, loads := togetherLoadingApp(t)
	c := &simulatedMulti{}
	pump := testMultiApp(t, a, c)
	a.pl.SetMode(player.ModeOne)
	a.multiJoin(true)
	pump()
	r := a.multi.room
	if r == nil || a.pl.Current() != nil {
		t.Fatal("personal song not stopped")
	}
	path, _ := sessionPath()
	saved, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	a.pl.PlayNow(netease.Track{ID: 43})
	a.pl.PlayQueue(loads.tracks, 1)
	a.pl.PlayNext(loads.tracks)
	a.pl.AddToQueue(loads.tracks)
	a.pl.Next()
	a.pl.Prev()
	a.pl.Seek(time.Second)
	a.pl.ToggleShuffle()
	a.pl.Clear()
	a.saveSession()
	after, e := os.ReadFile(path)
	if e != nil || string(after) != string(saved) || a.pl.Current() != nil || len(a.pl.Queue()) != 0 || a.pl.Shuffle() {
		t.Fatal("room overwrote queue")
	}
	a.applyMulti(r, multiPoll{err: &netease.TogetherError{Code: 488}})
	if a.pl.Room != nil || a.multi.room != nil || len(a.pl.Queue()) != 3 || a.pl.Playing() || a.pl.Current().ID != 1 || a.pl.Mode() != player.ModeOne || a.pl.Position() != 10*time.Second {
		t.Fatal("queue, mode or position not restored")
	}
	loads.settle(t, a, 1)
}

// The real decoder receives the current room song, follows a switch locally
// paused, and releases the room without resuming the personal playlist.
func TestMultiFollow(t *testing.T) {
	a, loads := togetherLoadingApp(t)
	c := &simulatedMulti{track: make(chan int64, 1), release: make(chan netease.Track, 1)}
	pump := testMultiApp(t, a, c)
	a.multiJoin(true)
	pump()
	r := a.multi.room
	a.toggleMulti()
	at := time.Now()
	for i := 1; i <= 2; i++ {
		tr := loads.tracks[i]
		tr.Duration = 10000
		want := time.Duration(i) * time.Second
		p := &netease.MultiPlayback{Song: tr.ID, Version: int64(i), Played: want, At: at.Add(time.Duration(i) * time.Minute), Duration: 10 * time.Second}
		a.applyMulti(r, multiPoll{snap: netease.MultiSnapshot{RoomID: r.id, Playback: p}})
		select {
		case id := <-c.track:
			if id != tr.ID {
				t.Fatalf("requested %v instead of %v", id, tr.ID)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no song request")
		}
		c.release <- tr
		pump()
		loads.settle(t, a, 1)
		if a.pl.Err() != "" || a.pl.Playing() || !r.paused || a.pl.Current() == nil || a.pl.Current().ID != tr.ID || (a.pl.Position()-want).Abs() > 120*time.Millisecond {
			t.Fatalf("wrong selection, pause or position: %v %v %v", a.pl.Current(), a.pl.Position(), a.pl.Err())
		}
	}
	a.applyMulti(r, multiPoll{err: errors.New("offline"), failures: 2})
	if !r.lost || !r.reconnecting {
		t.Fatal("not reconnecting")
	}
	s := sampleMulti()
	s.Playback = r.music
	s.Online = 6
	a.applyMulti(r, multiPoll{snap: s})
	if r.lost || r.reconnecting || r.count != 6 || !r.paused || a.pl.Playing() {
		t.Fatal("reconnect changed local pause or missed member update")
	}
	a.finishMulti("")
	loads.settle(t, a, 1)
	if a.pl.Current() == nil || a.pl.Current().ID != 1 || len(a.pl.Queue()) != 3 || a.pl.Playing() || a.pl.Room != nil {
		t.Fatal("wrong original queue after leave")
	}
}

// Exercise the normal launch path in a child process so that no global
// app settings survive the test. Neither profile has the installed name.
func TestMultiBuildIsolation(t *testing.T) {
	if os.Getenv("MULTI_PROFILE_CHECK") != "1" {
		dir := t.TempDir()
		cmd := exec.Command(os.Args[0], "-test.run=^TestMultiBuildIsolation$", "-test.timeout=12s")
		cmd.Env = append(os.Environ(), "MULTI_PROFILE_CHECK=1", "CLOUDY_MCP_PROFILE=", "LOCALAPPDATA="+dir, "APPDATA="+dir, "XDG_CACHE_HOME="+dir, "HOME="+dir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("profile check: %v %s", err, out)
		}
		return
	}
	if err := prepareMultiBuild(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(exe), multiPortableDir)
	if !multiBuild || mygo.App.Name() != "Cloudy Multi P3" {
		t.Fatal("wrong package name")
	}
	for key, sub := range map[mygo.PathName]string{
		mygo.PathUserData: "data", mygo.PathCache: "cache", mygo.PathLogs: "logs", mygo.PathTemp: "temp", mygo.PathMusic: "music", mygo.PathDownloads: "downloads",
	} {
		path, e := mygo.App.Path(key)
		if e != nil || path != filepath.Join(dir, sub) {
			t.Fatalf("unsafe path %s %s %v", key, path, e)
		}
	}
	if a := newTestApp(); a.openAtLogin() {
		t.Fatal("shared autostart")
	}
}

// An unavailable LocalAppData must not prevent a portable build from
// opening. Both layout choices are independent of the working directory.
func TestMultiStartupPaths(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "unavailable")
	if err := os.WriteFile(blocked, []byte("marker"), 0600); err != nil {
		t.Fatal(err)
	}
	p := t.TempDir()
	local := t.TempDir()
	assertRoot := func(exeDir, user, want string) {
		t.Helper()
		got, err := multiProfileRoot(exeDir, user)
		if err != nil || got != want {
			t.Fatalf("profile %s, want %s, err %v", got, want, err)
		}
		for _, sub := range multiFolders {
			entries, err := os.ReadDir(filepath.Join(got, sub))
			if err != nil || len(entries) != 0 {
				t.Fatalf("unexpected %s folder or leftover probe: %v %v", sub, entries, err)
			}
		}
	}
	assertRoot(p, blocked, filepath.Join(p, multiPortableDir))
	assertRoot(p, "", filepath.Join(p, multiPortableDir))
	assertRoot(blocked, local, filepath.Join(local, "Cloudy-MultiListen-P3"))
	assertRoot(t.TempDir(), local, filepath.Join(local, "Cloudy-MultiListen-P3"))
	assertRoot(p, local, filepath.Join(p, multiPortableDir))
	if got, e := multiProfileRoot(blocked, blocked); e == nil || got != "" {
		t.Fatal("accepted unwritable profile")
	}
}

// Only an existing copy of this exact build path may receive a show
// request. A background launch may detect it but never focus it.
func TestMultiReopen(t *testing.T) {
	for _, tc := range []struct {
		name, path            string
		isolated, show, found bool
	}{
		{"Cloudy Multi P3", "test.exe", false, true, true},
		{"Cloudy Multi P3", "test.exe", false, false, true},
		{"Cloudy", "test.exe", false, true, false},
		{"Cloudy Multi P3", "other.exe", false, true, false},
		{"Cloudy Multi P3", "test.exe", true, true, false},
	} {
		client, server := net.Pipe()
		result := make(chan bool, 1)
		go func() {
			defer client.Close()
			result <- showExistingMulti(client, "test.exe", tc.show)
		}()
		server.SetDeadline(time.Now().Add(3 * time.Second))
		dec, enc := json.NewDecoder(server), json.NewEncoder(server)
		var request automationRequest
		if e := dec.Decode(&request); e != nil || request.Action != "hello" {
			t.Fatalf("hello: %v", e)
		}
		if e := enc.Encode(automationResponse{App: &automationApp{Name: tc.name, Exe: tc.path, Isolated: tc.isolated}}); e != nil {
			t.Fatal(e)
		}
		if tc.show && tc.found {
			if e := dec.Decode(&request); e != nil || request.Action != "show" || !request.Focus || request.Window != "main" {
				t.Fatalf("show: %+v %v", request, e)
			}
			if e := enc.Encode(automationResponse{}); e != nil {
				t.Fatal(e)
			}
		} else if e := dec.Decode(&request); e == nil {
			t.Fatal("unexpected focus")
		}
		server.Close()
		if got := <-result; got != tc.found {
			t.Fatalf("got %t for %+v", got, tc)
		}
	}
}

// A delayed track lookup from a previous play instance cannot replace a
// newer one. An unavailable song must not trigger endless immediate retries.
func TestMultiNoStaleTrack(t *testing.T) {
	a := newTestApp()
	c := &simulatedMulti{track: make(chan int64, 3), release: make(chan netease.Track, 3)}
	pump := testMultiApp(t, a, c)
	a.multiJoin(true)
	pump()
	r := a.multi.room
	at := time.Unix(400, 0)
	issue := func(id int64, version int64, occ string) {
		p := &netease.MultiPlayback{Song: id, Version: version, Occurrence: occ, At: at.Add(time.Duration(version) * time.Second)}
		a.applyMulti(r, multiPoll{snap: netease.MultiSnapshot{RoomID: r.id, Playback: p}})
	}
	issue(1, 1, "A")
	if <-c.track != 1 {
		t.Fatal("wrong song")
	}
	issue(2, 2, "B")
	if <-c.track != 2 {
		t.Fatal("wrong next song")
	}
	issue(1, 1, "A")
	if r.music.Song != 2 {
		t.Fatal("old sample accepted")
	}
	// Deliver both lookups as unavailable. Only the latest may set error.
	c.release <- netease.Track{}
	c.release <- netease.Track{}
	pump()
	pump()
	if a.pl.Current() != nil || r.problem == "" || r.pending || r.count != 5 {
		t.Fatal("wrong player state after old lookup")
	}
	old := r.selection
	issue(2, 2, "B")
	if r.selection != old {
		t.Fatal("retry storm")
	}
	issue(2, 3, "C")
	if <-c.track != 2 || r.selection == old {
		t.Fatal("repeated song not treated as new")
	}
	a.finishMulti("")
	c.release <- netease.Track{ID: 2}
	pump()
	if a.pl.Current() != nil {
		t.Fatal("late reply restarted after leave")
	}
}

type emptyStatusService struct{ *simulatedMulti }

func (*emptyStatusService) Status(context.Context) (netease.MultiSnapshot, error) {
	return netease.MultiSnapshot{}, netease.ErrMultiNoStatus
}
func (*emptyStatusService) Beat(_ context.Context, id string) (netease.MultiSnapshot, error) {
	return netease.MultiSnapshot{RoomID: id, Playback: &netease.MultiPlayback{Song: 42}}, nil
}

// A status refresh that returns {} cannot kick a listener out of a
// previously confirmed room while that room's heartbeat still works.
func TestMultiEmptyStatusRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	wake := make(chan struct{}, 1)
	wake <- struct{}{}
	var result multiPoll
	runMultiSync(ctx, &emptyStatusService{&simulatedMulti{}}, sampleMulti(), wake, func(p multiPoll) { result = p; cancel() })
	if result.err != nil || result.status || result.snap.RoomID != "sample" || result.snap.Playback == nil || result.snap.Playback.Song != 42 {
		t.Fatalf("heartbeat failed: %+v", result)
	}
}

// Poll the room at the server's interval, adjust at the edge and back off on failure.
func TestMultiPollSchedule(t *testing.T) {
	at := time.Unix(1000, 0)
	s := multiSchedule{beatAt: at.Add(8 * time.Second)}
	p := &netease.MultiPlayback{At: at, Song: 1, Duration: 30 * time.Second, Played: 28 * time.Second}
	s.received(at, true, netease.MultiSnapshot{Beat: 8 * time.Second, Playback: p}, nil)
	if d, status := s.next(at); !status || d != 2100*time.Millisecond {
		t.Fatalf("song change scheduled at %s status %v", d, status)
	}
	if d, status := s.next(at.Add(10 * time.Second)); status || d != 0 {
		t.Fatalf("missed overdue heartbeat: %s status %v", d, status)
	}
	for i, secs := range []int{2, 4, 8, 16, 32, 32} {
		s.received(at, false, netease.MultiSnapshot{}, errors.New("connection"))
		if d, status := s.next(at); !status || d != time.Duration(secs)*time.Second {
			t.Fatalf("retry %d in %s", i, d)
		}
	}
	if sameMultiTrack(p, &netease.MultiPlayback{Song: 1, Version: 9, Played: time.Second}) {
		t.Fatal("missed adjacent repeat")
	}
}

// Inspect the actual panel with and without glass, wide/narrow, both themes.
func TestMultiFrames(t *testing.T) {
	dir := os.Getenv("MULTI_FRAMES")
	if dir == "" {
		t.Skip()
	}
	for _, scene := range []string{"guest", "entry", "invite", "room", "small", "lost", "now"} {
		a := newTestApp()
		accentHome(a)
		dark := scene == "room" || scene == "invite" || scene == "now"
		narrow := scene == "small" || scene == "guest"
		w, h := 1180, 780
		if narrow {
			w, h = 880, 580
			a.settings.opaque = true
		}
		if scene != "guest" {
			a.profile = &netease.Profile{UserID: 1, Nickname: "云朵"}
		}
		if scene == "invite" {
			a.multi.link = testMultiLink
			a.multi.issue = "这是双人邀请，请从「双人一起听」加入"
		}
		if scene == "room" || scene == "small" || scene == "lost" || scene == "now" {
			snap := sampleMulti()
			a.multi.room = &multiRoom{id: snap.RoomID, members: snap.Members, count: 5, owner: 2, music: &netease.MultiPlayback{Song: 1}, reconnecting: scene == "lost"}
			if scene == "lost" {
				a.multi.issue = "退出未确认，请检查网络后再试"
			}
			if scene == "small" {
				a.multi.room.count = 8
				a.multi.room.members[0].Nickname = "很长很长的昵称用来检查窗口是否能正常显示成员名称"
			}
			a.pl.Cue([]netease.Track{{ID: 1, Name: "海边散步", Artists: []netease.Artist{{Name: "云朵电台"}}, Duration: 228000}})
			a.pl.Hold(124 * time.Second)
			if scene == "now" {
				a.nowPlaying = true
			}
		}
		tt := ui.NewTester(a.view, w, h)
		tt.SetDark(dark)
		settle(tt)
		a.multi.panel, a.together.open = true, true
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
