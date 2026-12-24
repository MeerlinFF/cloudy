package netease

import (
	"context"
	"errors"
	"strings"
	"testing"
)

const p3Room = "ABC_123-x"
const p3Occurrence = "8099999999999999111"
const p3WaitingID = "123456789012345678901234"
const p3Queue = `{"code":200,"data":{"songLists":[{"songInfo":{"resourceId":42,"bizId":8099999999999999111,"title":"海边散步"}},{"rcmdUid":"7","nickname":"深海","songInfo":{"resourceId":"42","bizId":123456789012345678901234,"title":"海边散步","artistName":["云朵","电台"],"upCnt":"5","uped":false}}],"page":{"more":true,"cursor":"next"}}}`
const p3OK = `{"code":200,"data":{"failedCode":0}}`

func TestMultiCreatePrivate(t *testing.T) {
	const created = `{"code":200,"data":{"success":true,"multiLtRoomSnapshot":` + multiExample + `}}`
	ctx := t.Context()
	for _, steps := range [][]multiStep{
		{{"status/get", vacant}, {"room/create", created}},
		{{"status/get", `{"code":200,"data":{}}`}, {"room/create", `{"code":200,"data":{"success":true}}`}, {"status/get", currentMulti}},
	} {
		c := mockMulti(t, steps...)
		s, err := c.Create(ctx, 42)
		if err != nil || s.Owner != 7 || s.RoomID != p3Room {
			t.Fatal(s, err)
		}
	}
	if _, e := mockMulti(t).Create(ctx, 0); e == nil {
		t.Fatal("no starting song")
	}
	if _, e := mockMulti(t, multiStep{"status/get", currentMulti}).Create(ctx, 42); !errors.Is(e, ErrMultiChanged) {
		t.Fatal(e)
	}
	for _, body := range []string{
		`{"code":200,"data":{}}`,
		`{"code":200,"data":{"success":false,"failedCode":"MULTI_SONG_NOT_SATISFIED"}}`,
		strings.Replace(created, `"creatorId":7`, `"creatorId":8`, 1),
		strings.Replace(created, `"creatorId":7`, `"creatorId":7,"roomBizType":"2"`, 1),
	} {
		c := mockMulti(t, multiStep{"status/get", vacant}, multiStep{"room/create", body})
		if _, e := c.Create(ctx, 42); e == nil {
			t.Fatal("accepted ambiguous creation")
		}
	}
	// On timeout the client suggests restore, never a second POST.
	c := mockMulti(t, multiStep{"status/get", vacant}, multiStep{"room/create", `{`})
	if _, e := c.Create(ctx, 42); e == nil || !strings.Contains(e.Error(), "恢复房间") {
		t.Fatal(e)
	}
}

func TestMultiInviteRoundtrip(t *testing.T) {
	i := MultiInvite{RoomID: p3Room, Inviter: "888"}
	if i.URL() != multiURL {
		t.Fatal("mobile URL format")
	}
	if got, e := ParseMultiInvite(i.URL()); e != nil || got != i {
		t.Fatal(e)
	}
	for _, bad := range []MultiInvite{{"", "32"}, {"a&x=1", "42"}, {"room", "-1"}, {"room", ""}} {
		if bad.URL() != "" {
			t.Fatal("invalid invitation generated")
		}
	}
}

func TestMultiQueuePage(t *testing.T) {
	data := strings.Replace(currentMulti, `"playedTime":40125`, `"playedTime":40125,"waitSongCount":1,"nextSongs":[{"songBizId":"8099999999999999111"},{"songBizId":"45"},{"songBizId":45},{"songBizId":"46"}]`, 1)
	c := mockMulti(t, multiStep{"status/get", data}, multiStep{"wait/song/list", p3Queue}, multiStep{"wait/song/list", `{"code":200,"data":{"songLists":[]}}`})
	s, e := c.Status(t.Context())
	if e != nil || s.Playback.Waiting != 2 {
		t.Fatal(e)
	}
	page, e := c.Queue(t.Context(), p3Room, "")
	if e != nil || len(page.Songs) != 2 || page.Next != "next" {
		t.Fatal(page, e)
	}
	v := page.Songs[1]
	if v.By != 7 || v.Votes != 5 || v.BizID != p3WaitingID || v.Artist != "云朵 / 电台" || v.Song != 42 {
		t.Fatal(v)
	}
	if v, e := c.Queue(t.Context(), p3Room, page.Next); e != nil || len(v.Songs) != 0 || v.Next != "" {
		t.Fatal(e)
	}
	for _, bad := range []string{
		`{"code":200,"data":{}}`,
		`{"code":200,"data":{"songLists":[{}]}}`,
		`{"code":200,"data":{"songLists":[],"page":{"more":true}}}`,
		p3Queue,
	} {
		if _, e := mockMulti(t, multiStep{"wait/song/list", bad}).Queue(t.Context(), p3Room, "next"); e == nil {
			t.Fatal("bad page accepted")
		}
	}
}

func TestMultiRoomCommands(t *testing.T) {
	status := multiStep{"status/get", currentMulti}
	for _, kind := range []MultiOperation{MultiRecommend, MultiUpvote, MultiNext, MultiRemove} {
		cmd := MultiCommand{Kind: kind, Song: 42, BizID: p3Occurrence}
		steps := []multiStep{status}
		body := p3OK
		if kind == MultiRemove || kind == MultiUpvote {
			cmd.BizID = p3WaitingID
			steps = append(steps, multiStep{"wait/song/list", p3Queue})
			body = `{"code":200,"data":{"result":true}}`
		}
		if kind == MultiNext {
			body = `{"code":200,"data":{"failedCode":0,"roomSongInfo":{"playSong":{"songId":42,"songBizId":"911"},"playedTime":0,"version":6}}}`
		}
		c := mockMulti(t, append(steps, multiStep{"song/operate", body})...)
		p, e := c.Operate(t.Context(), p3Room, cmd)
		if e != nil {
			t.Fatal(kind, e)
		}
		if kind == MultiNext && (p == nil || p.Occurrence != "911" || p.Song != 42) {
			t.Fatal(p)
		}
	}
	// A phone client can refresh the same song under a new business ID.
	for _, body := range []string{strings.Replace(currentMulti, p3Occurrence, "22", 1), strings.Replace(currentMulti, p3Room, "elsewhere", 1), vacant} {
		c := mockMulti(t, multiStep{"status/get", body})
		if _, e := c.Operate(t.Context(), p3Room, MultiCommand{Kind: MultiNext, Song: 42, BizID: p3Occurrence}); e == nil {
			t.Fatal("skipped stale entry")
		}
	}
	for _, cmd := range []MultiCommand{{Kind: 99, Song: 42}, {Kind: MultiNext, Song: 42}, {Kind: MultiNext, Song: 42, BizID: "invalid"}, {Kind: MultiRecommend}} {
		if _, e := mockMulti(t).Operate(t.Context(), p3Room, cmd); e == nil {
			t.Fatal("bad action")
		}
	}
	for _, body := range []string{`{"code":200,"data":{}}`, `{"code":200,"data":{"result":true}}`, `{"code":200,"data":{"failedCode":0,"result":false}}`, `{"code":200,"data":{"failedCode":1,"failedMessage":"房主才可以切歌"}}`, `{"code":403,"message":"无权操作"}`, `{}`} {
		c := mockMulti(t, status, multiStep{"song/operate", body})
		_, e := c.Operate(t.Context(), p3Room, MultiCommand{Kind: MultiNext, Song: 42, BizID: p3Occurrence})
		if e == nil || strings.Contains(body, "房主") && !strings.Contains(e.Error(), "房主") {
			t.Fatal("ignored rejection", e)
		}
	}
	c := mockMulti(t, multiStep{"status/get", `{"code":200,"data":{}}`}, multiStep{"heartbeat", `{"code":200,"data":{"roomId":"ABC_123-x","heartBeatDuration":6}}`}, multiStep{"song/operate", p3OK})
	if _, err := c.Operate(t.Context(), p3Room, MultiCommand{Kind: MultiRecommend, Song: 42}); err != nil {
		t.Fatal(err)
	}
}

func TestMultiVerifyBeforeRemove(t *testing.T) {
	status := multiStep{"status/get", currentMulti}
	cmd := MultiCommand{Kind: MultiRemove, Song: 42, BizID: p3WaitingID}
	for _, response := range []string{strings.Replace(p3Queue, `"rcmdUid":"7"`, `"rcmdUid":8,"selfRcmd":true`, 1), strings.Replace(p3Queue, p3WaitingID, "19", 1), strings.Replace(p3Queue, `"resourceId":"42"`, `"resourceId":43`, 1)} {
		c := mockMulti(t, status, multiStep{"wait/song/list", response})
		if _, e := c.Operate(t.Context(), p3Room, cmd); e == nil {
			t.Fatal("unowned or missing entry was removed")
		}
	}
	cmd.BizID = p3Occurrence
	if _, e := mockMulti(t, status).Operate(t.Context(), p3Room, cmd); e == nil {
		t.Fatal("removed current song")
	}
	c := mockMulti(t, status, multiStep{"wait/song/list", strings.Replace(p3Queue, `"uped":false`, `"uped":true`, 1)})
	if _, e := c.Operate(t.Context(), p3Room, MultiCommand{Kind: MultiUpvote, Song: 42, BizID: p3WaitingID}); e == nil {
		t.Fatal("double upvote")
	}
	c = mockMulti(t, status)
	ctx, cancel := context.WithCancel(t.Context())
	c.token = func(context.Context) (string, error) { cancel(); return "test", nil }
	if _, e := c.Operate(ctx, p3Room, MultiCommand{Kind: MultiNext, Song: 42, BizID: p3Occurrence}); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
}
