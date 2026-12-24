package netease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

const multiURL = "https://st.music.163.com/listen-together/multishare/index.html?roomId=ABC_123-x&inviterUid=888&isFLT=false"
const multiExample = `{"roomId":"ABC_123-x","multiRoomInfoDTO":{"creatorId":7},"multiLtRoomUserAgg":{"onlineNums":5,"onlineUserInfos":[{"uid":"7","nickname":"阿七","avatar":"https://p1.music.126.net/image"},{"userId":8,"nickname":"小八"},{"uid":"7"},{"uid":0},{"uid":"9007199254740997","nickname":"第三位"}]},"roomPlaySongInfo":{"playSong":{"songId":"42","songBizId":8099999999999999111},"songDuration":120000,"playedTime":40125,"version":5}}`

// A copied invitation may be surrounded by prose, or arrive HTML-escaped.
func TestMultiInvitationText(t *testing.T) {
	for _, txt := range []string{multiURL, "邀请你一起听，" + multiURL + "。", strings.ReplaceAll(multiURL, "&", "&amp;"), strings.ReplaceAll(multiURL, "&", `\&`), "[分享](" + multiURL + ")", "orpheus://nm/multiListenTogether/joinRoom?roomId=ABC_123-x&inviterId=888"} {
		full, e := ResolveTogetherURL(t.Context(), txt)
		if e != nil {
			t.Fatal(e)
		}
		inv, e := ParseMultiInvite(full)
		if e != nil || inv.RoomID != "ABC_123-x" || inv.Inviter != "888" {
			t.Fatalf("bad invitation %+v %v", inv, e)
		}
	}
	if _, e := ParseMultiInvite("来听 https://163cn.tv/xxxx"); !errors.Is(e, ErrMultiShort) {
		t.Fatal(e)
	}
}

// Never mistake another product's invite or a lookalike origin for this one.
func TestMultiRejectsWrongRoomOrHost(t *testing.T) {
	for _, s := range []string{
		"orpheus://nm/multiListenTogether/joinRoom?roomId=x&inviterId=1&inviterUid=2",
		"orpheus://nm/multiListenTogether/joinRoom?roomId=x&inviterId=1&isFLT=true",
		"orpheus://nm/multiListenTogether/joinRoom?roomId=x&inviterId=1&inviterId=2",
		"orpheus://other/multiListenTogether/joinRoom?roomId=x&inviterId=1",
		"orpheus://st.music.163.com/listen-together/multishare/index.html?roomId=x&inviterUid=2",
	} {
		if _, err := ParseMultiInvite(s); err == nil {
			t.Fatalf("accepted invalid mobile invitation %s", s)
		}
	}
	for _, s := range []string{"", strings.Replace(multiURL, "false", "true", 1), multiURL + "&isFLT=false", multiURL + "&roomId=other", multiURL + "&inviterUid=2", strings.Replace(multiURL, "888", "0", 1), strings.Replace(multiURL, "st.", "user@st.", 1), strings.Replace(multiURL, ".com/", ".com.bad.test/", 1), strings.Replace(multiURL, ".com/", ".com:8080/", 1), strings.Replace(multiURL, "ABC_123-x", "..%2Fetc", 1), strings.Replace(multiURL, "multishare", "share", 1)} {
		if _, err := ParseMultiInvite(s); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

type multiStep struct{ path, output string }

func mockMulti(t *testing.T, steps ...multiStep) *MultiClient {
	t.Helper()
	i := 0
	t.Cleanup(func() {
		if i != len(steps) {
			t.Errorf("got %d requests, want %d", i, len(steps))
		}
	})
	return &MultiClient{
		uid:   7,
		token: func(ctx context.Context) (string, error) { return "ephemeral", nil },
		send: func(_ context.Context, path string, p map[string]any, out any) error {
			if i >= len(steps) {
				t.Fatalf("unexpected request %s", path)
			}
			st := steps[i]
			i++
			want := multiPath + st.path
			if st.path == "room/create" {
				want = multiRoot + st.path
			}
			if path != want {
				t.Fatalf("%s != %s", path, st.path)
			}
			switch st.path {
			case "room/create":
				if len(p) != 5 || p["songId"] != int64(42) || p["checkToken"] != "ephemeral" || p["groupIds"] != "[]" || p["inviteUids"] != "[]" || p["type"] != 1 {
					t.Fatal("creation is not invitation-only")
				}
			case "song/operate":
				if len(p) != 5 || p["checkToken"] != "ephemeral" || p["roomId"] != "ABC_123-x" || p["songId"] != int64(42) {
					t.Fatal("wrong song request")
				}
				want := map[int]string{1: "0", 2: "123456789012345678901234", 4: "8099999999999999111", 7: "123456789012345678901234"}
				if id := want[p["operate"].(int)]; id == "" || p["bizId"] != id {
					t.Fatal("wrong occurrence")
				}
			case "wait/song/list":
				if len(p) != 2 || p["roomId"] != "ABC_123-x" || (p["page"] != `{"size":20,"cursor":""}` && p["page"] != `{"size":20,"cursor":"next"}`) {
					t.Fatal("wrong page")
				}
			case "ack":
				if p["roomId"] != "ABC_123-x" || p["inviterUid"] != "888" || p["checkToken"] != "ephemeral" || p["agree"] != true {
					t.Fatal("invalid join")
				}
			case "heartbeat":
				if len(p) != 1 || p["roomId"] != "ABC_123-x" {
					t.Fatal("sent local playback")
				}
			case "exit":
				if len(p) != 2 || p["exitType"] != "NORMAL_END" || p["roomId"] != "ABC_123-x" {
					t.Fatal("invalid exit")
				}
			}
			return json.Unmarshal([]byte(st.output), out)
		},
	}
}

const vacant = `{"code":200,"data":{"status":"NOT_IN_ROOM","multiLtRoomSnapshot":null}}`
const currentMulti = `{"code":200,"data":{"status":"IN_ROOM","multiLtRoomSnapshot":` + multiExample + `}}`

// An empty current-room response allows an explicit invite but never
// confirms membership, signs a user in, or triggers an automatic ACK.
func TestMultiEmptyStatusPreflight(t *testing.T) {
	const empty = `{"code":200,"data":{},"message":"success"}`
	inv, _ := ParseMultiInvite(multiURL)
	c := mockMulti(t, multiStep{"status/get", empty}, multiStep{"status/get", empty}, multiStep{"ack", `{"code":200,"data":{"success":true,"multiLtRoomSnapshot":` + multiExample + `}}`})
	if _, e := c.Status(t.Context()); !errors.Is(e, ErrMultiNoStatus) {
		t.Fatal(e)
	}
	if s, e := c.Join(t.Context(), inv); e != nil || s.RoomID != inv.RoomID || s.Online != 5 {
		t.Fatalf("join %v %v", s, e)
	}
	for _, bad := range []string{`{"code":200}`, `{"code":200,"data":null}`, `{"code":200,"data":{"status":"IN_ROOM"}}`, `{"code":200,"data":{"other":true}}`, `{"code":301,"data":{}}`} {
		a := mockMulti(t, multiStep{"status/get", bad})
		if _, e := a.Join(t.Context(), inv); e == nil {
			t.Fatal("accepted invalid preflight")
		}
	}
	b := mockMulti(t, multiStep{"status/get", empty}, multiStep{"ack", empty}, multiStep{"heartbeat", empty}, multiStep{"exit", empty})
	if _, e := b.Join(t.Context(), inv); e == nil {
		t.Fatal("empty ACK accepted")
	}
	if _, e := b.Beat(t.Context(), inv.RoomID); e == nil {
		t.Fatal("empty heartbeat accepted")
	}
	if e := b.Leave(t.Context(), inv.RoomID); e == nil {
		t.Fatal("empty exit accepted")
	}
}

// The mobile share can appear as a Markdown link whose label is also the URL.
func TestMultiShareMarkdown(t *testing.T) {
	id := strings.Repeat("a", 32) + "_1700000000000"
	u := strings.Replace(multiURL, "ABC_123-x", id, 1)
	txt := "[" + u + "](" + strings.ReplaceAll(u, "&", `\&`) + ")\u00a0"
	got, e := ParseMultiInvite(txt)
	if e != nil || got.RoomID != id || got.Inviter != "888" {
		t.Fatal(e)
	}
}

// Read the actual member aggregate and use a second status when the ACK only confirms membership.
func TestMultiJoinBeatExit(t *testing.T) {
	c := mockMulti(t, multiStep{"status/get", vacant}, multiStep{"ack", `{"code":200,"data":{"success":true}}`}, multiStep{"status/get", currentMulti},
		multiStep{"heartbeat", `{"code":200,"data":{"roomPlaySongInfo":{"playSong":{"songId":44,"songBizId":"12"},"playedTime":1500,"songDuration":4000,"forceSync":true,"version":9},"heartBeatDuration":6}}`},
		multiStep{"exit", `{"code":200,"data":{"success":true}}`})
	inv, _ := ParseMultiInvite(multiURL)
	s, err := c.Join(t.Context(), inv)
	if err != nil || s.Owner != 7 || s.Online != 5 || len(s.Members) != 3 || !s.MembersKnown || s.Members[2].ID != 9007199254740997 {
		t.Fatalf("%+v %v", s, err)
	}
	if p := s.Playback; p == nil || p.Occurrence != "8099999999999999111" || p.Song != 42 || p.Position(p.At.Add(875*time.Millisecond)) != 41*time.Second {
		t.Fatalf("%+v", p)
	}
	s, err = c.Beat(t.Context(), s.RoomID)
	if err != nil || s.Beat != 6*time.Second || s.MembersKnown || s.Playback == nil || !s.Playback.Force || s.Playback.Played != 1500*time.Millisecond || s.Playback.Song != 44 || s.Playback.Position(s.Playback.At.Add(time.Minute)) != 3900*time.Millisecond {
		t.Fatalf("%+v %v", s, err)
	}
	if err = c.Leave(t.Context(), s.RoomID); err != nil {
		t.Fatal(err)
	}
}

// Joining twice does not send an ACK. Another active room is left untouched.
func TestMultiExistingSession(t *testing.T) {
	c := mockMulti(t, multiStep{"status/get", currentMulti}, multiStep{"status/get", currentMulti})
	inv, _ := ParseMultiInvite(multiURL)
	if _, e := c.Join(t.Context(), inv); e != nil {
		t.Fatal(e)
	}
	inv.RoomID = "other"
	if _, e := c.Join(t.Context(), inv); !errors.Is(e, ErrMultiChanged) {
		t.Fatal(e)
	}
}

// A 200 without server confirmation and a wrong-room ACK cannot start or exit playback.
func TestMultiRequiresConfirmation(t *testing.T) {
	inv, _ := ParseMultiInvite(multiURL)
	for _, s := range []string{`{"code":200,"data":{}}`, `{"code":200,"data":{"success":false,"failedMsg":"无法加入"}}`, `{"code":200,"data":{"success":true,"multiLtRoomSnapshot":{"roomId":"another"}}}`} {
		c := mockMulti(t, multiStep{"status/get", vacant}, multiStep{"ack", s})
		if _, e := c.Join(t.Context(), inv); e == nil {
			t.Fatal("joined without proof")
		}
	}
	c := mockMulti(t, multiStep{"exit", `{"code":200,"data":{}}`}, multiStep{"heartbeat", `{"code":488,"message":"closed"}`})
	if e := c.Leave(t.Context(), "ABC_123-x"); e == nil {
		t.Fatal("exit not confirmed")
	}
	_, err := c.Beat(t.Context(), "ABC_123-x")
	var service *TogetherError
	if !errors.As(err, &service) || !service.Gone() {
		t.Fatal(err)
	}
}

// A missing snapshot during reconnect is not an empty room, and an empty room is not a current song.
func TestMultiSnapshotGaps(t *testing.T) {
	c := mockMulti(t, multiStep{"status/get", `{"code":200,"data":{"status":"RECONNECT_SUCCESS"}}`},
		multiStep{"status/get", `{"code":200,"data":{"multiLtRoomSnapshot":{"roomId":"abc","roomUserList":{"onlineUserInfos":[{"userId":1}]},"roomPlaySongInfo":{"playSong":null,"version":1}}}}`},
		multiStep{"status/get", `{"code":200,"data":{"multiLtRoomSnapshot":{"roomId":"abc","roomPlaySongInfo":{"playSong":{"songId":5},"playedTime":-1}}}}`})
	if _, e := c.Status(t.Context()); !errors.Is(e, errMultiInvalid) {
		t.Fatal(e)
	}
	s, e := c.Status(t.Context())
	if e != nil || s.Online != 1 || s.Playback == nil || s.Playback.Song != 0 {
		t.Fatalf("%+v %v", s, e)
	}
	if _, e := c.Status(t.Context()); !errors.Is(e, errMultiInvalid) {
		t.Fatal(e)
	}
}

// Opt-in transport smoke test: no saved session, no room mutation, no playback.
// Only print the service status, never the response or token.
func TestMultiAnonymousTransport(t *testing.T) {
	if os.Getenv("CLOUDY_MULTI_PUBLIC_CHECK") != "1" {
		t.Skip()
	}
	ctx, cancel := context.WithTimeout(t.Context(), 18*time.Second)
	defer cancel()
	c := NewMultiClient(0)
	_, e := c.Status(ctx)
	var service *TogetherError
	if errors.As(e, &service) {
		t.Logf("anonymous room status returned code %d", service.Code)
		if service.Code != 301 && service.Code != 302 && service.Code != 401 {
			t.Error("unexpected anonymous status")
		}
	} else if !errors.Is(e, ErrMultiInactive) {
		t.Errorf("unexpected response type %s", fmt.Sprintf("%T", e))
	}
	if key, err := c.token(ctx); err != nil || len(key) == 0 {
		t.Error("check service unavailable")
	} else {
		t.Log("check service returned a nonempty response")
	}
}
