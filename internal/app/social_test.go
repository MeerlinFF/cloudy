package app

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/nya-owo/cloudy/internal/music"
	"github.com/nya-owo/cloudy/internal/picture"
)

// socialAlbum shows the page of an album many saved, in a window w wide.
func socialAlbum(w int) (*app, *ui.Tester) {
	a := newTestApp()
	a.settings = defaultSettings()
	a.profile = &music.Account{ID: "1"}
	al := new(fixtureAlbum(music.Album{ID: "7", Name: "朔望凝待之庭 Where Roads Are Pledged to Cross", Thread: "R_AL_3_" + "7", Artists: []music.Artist{{ID: "1", Name: "HOYO-MiX"}}, Description: "第二张挪德卡莱篇OST正式上线，专辑分为三张分碟，共收录73首原声音乐。", ReleasedAt: 1773100800000}))
	for i := range 20 {
		al.Tracks = append(al.Tracks, fixtureTrack(int64(100+i), music.Track{Name: fmt.Sprintf("泊船入梦 %d", i+1), Artists: al.Artists, Duration: 120000}))
	}
	a.albums[neteaseRef(7)] = &albumData{album: fixtureAlbumPage(*al), counts: music.Counts{Saved: 15381, Comments: 292, Shares: 413}}
	a.route = route{page: pageAlbum, ref: neteaseRef(7)}
	tt := ui.NewTester(a.view, w, 800)
	tt.Frame()
	return a, tt
}

// 评论 on an album's page asks for the album's comments and brings them out,
// 收起评论 puts them away, and another page does not show them.
func TestAlbumComments(t *testing.T) {
	asked := make(chan string, 4)
	threadComments = func(_, thread string, offset, limit int) (*music.CommentPage, error) {
		asked <- thread
		return &music.CommentPage{}, nil
	}
	defer func() { threadComments = realThreadComments }()
	a, tt := socialAlbum(1500)
	if err := tt.Click("评论"); err != nil {
		t.Fatal(err)
	}
	if thread := wait(t, asked, "the comments"); thread != "R_AL_3_7" {
		t.Errorf("asked for the comments of %s", thread)
	}
	settle(tt)
	tt.Advance(time.Second)
	tt.Frame()
	if !a.pageCommentsOut() || a.more.social.k < 0.99 {
		t.Fatalf("out %v, %v of the way", a.pageCommentsOut(), a.more.social.k)
	}
	if err := tt.Click("收起评论"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.pageCommentsOut() {
		t.Error("the cross left the comments out")
	}
	a.togglePageComments()
	a.open(route{page: pageHome})
	if a.pageCommentsOut() {
		t.Error("the comments stayed out over another page")
	}
	a.back()
	if a.pageCommentsOut() {
		t.Error("the comments came out again, the page gone back to")
	}
}

// What is done with an album's comments goes to the album's thread, not to
// that of the song playing, whose comments stay as they are.
func TestAlbumCommentsApartFromTheSong(t *testing.T) {
	type call struct {
		thread string
		id     string
	}
	likes, deletes := make(chan call, 2), make(chan call, 2)
	likeComment = func(_, thread, id string, like bool) error { likes <- call{thread, id}; return nil }
	deleteComment = func(_, thread, id string) error { deletes <- call{thread, id}; return nil }
	defer func() { likeComment, deleteComment = realLikeComment, realDeleteComment }()
	a, tt := socialAlbum(1500)
	own, other := music.Comment{ID: "9", Text: "我的"}, music.Comment{ID: "8", Text: "神专"}
	own.AuthorID, other.AuthorID = "1", "2"
	a.comments = commentState{track: neteaseKey(5), thread: "R_SO_4_5", loaded: true, total: 1, latest: []music.Comment{{ID: "9"}}}
	a.more.social = pageSocial{out: true, at: a.route, gen: a.accountGen,
		cs: commentState{source: music.NetEase, thread: "R_AL_3_7", loaded: true, total: 292, latest: []music.Comment{own, other}}}
	tt.Frame()
	tt.Advance(2 * time.Second)
	tt.Frame()
	if err := tt.Click("赞"); err != nil {
		t.Fatal(err)
	}
	if got := wait(t, likes, "the like"); got != (call{"R_AL_3_7", "9"}) {
		t.Errorf("liked %+v", got)
	}
	tt.Frame()
	if err := tt.Click("删除评论"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确认删除评论"); err != nil {
		t.Fatal(err)
	}
	if got := wait(t, deletes, "the delete"); got != (call{"R_AL_3_7", "9"}) {
		t.Errorf("deleted %+v", got)
	}
	if n := a.pageCommentCount(292); n != 291 {
		t.Errorf("the page counts %d comments", n)
	}
	if len(a.comments.latest) != 1 || a.comments.latest[0].Liked {
		t.Error("the song's comments changed with the album's")
	}
}

// Saving an album counts the listener in, unsaving it out, and numbers
// asked for before that do not undo it.
func TestAlbumSavedCounted(t *testing.T) {
	a, _ := socialAlbum(1200)
	d := a.albums[neteaseRef(7)]
	rev := d.countsRev
	a.setAlbumSaved(d.album.Album, true)
	if d.counts.Saved != 15382 {
		t.Errorf("saved by %d", d.counts.Saved)
	}
	d.countsCame(music.Counts{Saved: 15381}, rev, nil)
	if d.counts.Saved != 15382 {
		t.Error("numbers from before the save took its place")
	}
	a.setAlbumSaved(d.album.Album, false)
	a.setAlbumSaved(d.album.Album, false)
	if d.counts.Saved != 15381 {
		t.Errorf("unsaved: saved by %d", d.counts.Saved)
	}
	d.countsCame(music.Counts{}, d.countsRev, errors.New("offline"))
	if d.counts.Comments != 292 {
		t.Error("a failure lost the numbers")
	}
}

// A playlist counts the listener in as they save it, and out again as
// NetEase refuses.
func TestPlaylistSavedCounted(t *testing.T) {
	a := editTestApp()
	pl := new(fixtureList(music.Playlist{ID: "30", SavedCount: 41010}))
	a.playlists[neteaseRef(30)] = pl
	at := a.setSaved(neteaseRef(30), *pl, true, 0)
	if pl.SavedCount != 41011 {
		t.Errorf("saved by %d", pl.SavedCount)
	}
	a.setSaved(neteaseRef(30), *pl, false, max(at, 0))
	a.setSaved(neteaseRef(30), *pl, false, 0)
	if pl.SavedCount != 41010 {
		t.Errorf("undone: saved by %d", pl.SavedCount)
	}
}

// 分享 on an album's page copies its link, and a private playlist, whose
// link nobody else can open, offers none.
func TestSharePage(t *testing.T) {
	var copied string
	old := copyText
	copyText = func(s string) error { copied = s; return nil }
	defer func() { copyText = old }()
	_, tt := socialAlbum(1200)
	if err := chooseItem(tt, "分享", "复制专辑链接"); err != nil {
		t.Fatal(err)
	}
	if copied != "https://music.163.com/album?id=7" {
		t.Errorf("copied %q", copied)
	}
	a := editTestApp()
	a.playlists[neteaseRef(10)].OwnerID, a.playlists[neteaseRef(10)].Private = a.myID(), true
	tt = ui.NewTester(a.view, 1200, 800)
	tt.Frame()
	if _, ok := tt.Find("分享"); ok {
		t.Error("a private playlist offers its link")
	}
}

// 下载 on an album's page asks first, and queues its songs only once
// confirmed.
func TestAlbumDownloadAsks(t *testing.T) {
	a, tt := socialAlbum(1200)
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	settle(tt)
	if !a.dl.confirm.open || a.dl.queue.running != nil {
		t.Fatalf("asked %v, job %+v", a.dl.confirm.open, a.dl.queue.running)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.dl.confirm.open || a.dl.queue.running != nil || len(a.dl.queue.waiting) != 0 {
		t.Error("cancelling downloaded")
	}
}

// The page ends before the drawer begins: its scroll bar was under it.
func TestPageEndsBeforeTheDrawer(t *testing.T) {
	for _, w := range []float32{pageDrawerFrom, 1457} {
		if end, drawer := w-pageRoom(w, 1), w-16-pageDrawerWidth(w); end > drawer-4 {
			t.Errorf("a page %v wide ends at %v, the drawer begins at %v", w, end, drawer)
		}
	}
}

// The cover's colors behind the top of a page go on behind the drawer of
// comments: they ended where the page makes room for it, and the plain page
// showed around the drawer (#736).
func TestPageAuraGoesBehindTheDrawer(t *testing.T) {
	a, _ := socialAlbum(1707)
	a.motion = motionOff
	a.settings.GlobalGlass, a.settings.MainGlass, a.settings.SidebarGlass = false, false, false // 纯色
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{30, 60, 220, 255}), image.Point{}, draw.Src)
	url := "https://example.invalid/aura.jpg"
	bmp := ui.NewBitmap(img)
	a.art.add(picture.Sized(url, 600)+"#backdrop", &artwork{bmp: bmp, backdrop: bmp, tint: ui.RGB(30, 60, 220), used: time.Now(), size: 1})
	a.albums[neteaseRef(7)].album.Album.ImageURL = url
	a.more.social = pageSocial{at: a.route, gen: a.accountGen, cs: commentState{thread: "R_AL_3_7", loaded: true}}
	tt := ui.NewTester(a.view, 1707, 800)
	look := func(out bool) color.RGBA {
		a.more.social.out = out
		tt.Frame()
		tt.Advance(2 * time.Second)
		tt.Frame()
		// Between the drawer and the window's edge.
		m := tt.Image()
		return m.RGBAAt(m.Bounds().Dx()*1699/1707, m.Bounds().Dy()*150/800)
	}
	in, out := look(false), look(true)
	if in.B < in.R+40 {
		t.Fatalf("no cover's color at the page's edge: %v", in)
	}
	if out != in {
		t.Errorf("beside the drawer the page is %v, without the drawer %v", out, in)
	}
}

// With NM_FRAMES set, saves the pages with their numbers, the comments in
// and out, in both appearances and at four widths, for looking at them.
func TestSocialFrames(t *testing.T) {
	dir := os.Getenv("NM_FRAMES")
	if dir == "" {
		t.Skip("set NM_FRAMES to a directory to save frames")
	}
	comments := func(thread string) commentState {
		cs := commentState{thread: thread, loaded: true, total: 292}
		for i, text := range []string{"disc1\n1~7 皮拉米达城\n8 皮拉米达码头\n9~10 魔女的花园", "挪二专真的杀疯了，延续一专北欧风格的同时做出了探索", "最喜欢主题曲和柔月下的暗鸦了", "神专"} {
			cm := music.Comment{ID: strconv.FormatInt(int64(i+1), 10), Text: text, Time: 1773800000000, Likes: 449 - 100*i}
			cm.Author, cm.Location = "听众", "北京"
			if i < 2 {
				cs.hot = append(cs.hot, cm)
			} else {
				cs.latest = append(cs.latest, cm)
			}
		}
		return cs
	}
	for _, page := range []string{"album", "saved", "liked"} {
		for _, dark := range []bool{false, true} {
			for _, w := range []int{880, 1180, 1440, 1707} {
				for _, out := range []bool{false, true} {
					a, _ := socialAlbum(w)
					thread := "R_AL_3_7"
					if page != "album" {
						pl := new(fixtureList(music.Playlist{ID: "30", Name: "原神bgm精选，学习工作用（至冬已更新）", Description: "所有专辑从头到尾听过一遍后，个人最喜欢的曲子们", PlayCount: 1694961, Tracks: a.albums[neteaseRef(7)].album.Tracks, SavedCount: 41010, Comments: 262, Shares: 402}))
						pl.OwnerID, pl.Owner = "2", "Ritabita"
						if page == "liked" {
							pl.OwnerID, pl.Fixed, pl.SavedCount, pl.Shares, pl.Description = "1", true, 1, 0, ""
						} else {
							pl.Saved = true
						}
						for i := range pl.Tracks {
							pl.Tracks[i].Album.ImageURL = fmt.Sprint("cover", i)
						}
						a.playlists[neteaseRef(30)] = pl
						a.route, thread = route{page: pagePlaylist, ref: neteaseRef(30)}, "A_PL_0_30"
					}
					a.more.social = pageSocial{out: out, at: a.route, gen: a.accountGen, cs: comments(thread)}
					tt := ui.NewTester(a.view, w, 800)
					tt.SetDark(dark)
					tt.Frame()
					tt.Advance(2 * time.Second)
					tt.Frame()
					f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%s-%v-%d-%v.png", page, dark, w, out)))
					if err != nil {
						t.Fatal(err)
					}
					if err := png.Encode(f, tt.Image()); err != nil {
						t.Fatal(err)
					}
					f.Close()
				}
			}
		}
	}
}

// Shared by none, the share button is its icon alone, round; shared, it
// says how many, as the comments do.
func TestShareIsAnIcon(t *testing.T) {
	a := newTestApp()
	n := 0
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Children(func() {
			a.sharePill(c, "歌单", "喜欢的音乐", "https://music.163.com/playlist?id=1", n, headFit{pad: 18, gap: 10})
		})
	}, 600, 200)
	tt.Frame()
	// Its name is the button's label, not a text of its own.
	if got := tt.Texts(); len(got) != 1 {
		t.Errorf("the share button shows %q", got)
	}
	if r, ok := tt.Find("分享"); !ok || r.W != 36 || r.H != 36 {
		t.Errorf("the share button is %v (found %v), want 36 × 36", r, ok)
	}
	n = 1200
	tt.Frame()
	if !tt.HasText(count(1200)) {
		t.Errorf("shared 1200 times, it shows %q", tt.Texts())
	}
}
