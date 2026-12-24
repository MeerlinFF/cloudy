package netease

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Room commands are explicit. Polling never publishes the listener's queue,
// position or transport controls.
const multiRoot = "/api/listen/together/multi/"
const multiPath = multiRoot + "match/"

var (
	ErrMultiInactive = errors.New("当前没有多人房间，可以粘贴好友的邀请加入")
	ErrMultiNoStatus = errors.New("未查到当前房间，请粘贴多人邀请并点「加入房间」")
	ErrMultiChanged  = errors.New("账号已在另一个多人房间，请先恢复并退出原房间")
	errMultiInvalid  = errors.New("网易云返回的房间资料不完整，请稍后重试")
)

type MultiMember struct {
	ID               int64
	Nickname, Avatar string
}

type MultiPlayback struct {
	Song             int64
	Occurrence       string
	RecommendedBy    int64
	Waiting          int
	Version          int64
	At               time.Time
	Played, Duration time.Duration
	Force            bool
}

func (p MultiPlayback) Position(now time.Time) time.Duration {
	d := p.Played + max(0, now.Sub(p.At))
	if p.Duration > 0 {
		d = min(d, max(0, p.Duration-100*time.Millisecond))
	}
	return d
}

type MultiSnapshot struct {
	RoomID       string
	Members      []MultiMember
	MembersKnown bool
	Online       int
	Owner        int64
	RoomType     int
	Playback     *MultiPlayback
	Beat         time.Duration
}

type multiPerson struct {
	UID       TogetherID `json:"uid"`
	UserID    TogetherID `json:"userId"`
	Nickname  string     `json:"nickname"`
	Avatar    string     `json:"avatar"`
	AvatarURL string     `json:"avatarUrl"`
}
type multiPeople struct {
	Count  TogetherID    `json:"onlineNums"`
	People []multiPerson `json:"onlineUserInfos"`
}
type multiRoomInfo struct {
	RoomType TogetherID    `json:"roomBizType"`
	Creator  TogetherID    `json:"creatorId"`
	People   []multiPerson `json:"roomUsers"`
}
type multiSongInfo struct {
	Waiting TogetherID `json:"waitSongCount"`
	Next    []struct {
		Biz json.RawMessage `json:"songBizId"`
	} `json:"nextSongs"`
	Track    json.RawMessage `json:"playSong"`
	Played   *int64          `json:"playedTime"`
	Duration int64           `json:"songDuration"`
	Version  int64           `json:"version"`
	Force    bool            `json:"forceSync"`
}
type multiWire struct {
	ID          string         `json:"roomId"`
	People      *multiPeople   `json:"multiLtRoomUserAgg"`
	OtherPeople *multiPeople   `json:"roomUserList"`
	Info        *multiRoomInfo `json:"multiRoomInfoDTO"`
	OtherInfo   *multiRoomInfo `json:"roomInfo"`
	Music       *multiSongInfo `json:"roomPlaySongInfo"`
	Interval    TogetherID     `json:"heartBeatDuration"`
}

func (w multiWire) snapshot(at time.Time) (MultiSnapshot, error) {
	s := MultiSnapshot{RoomID: w.ID}
	if len(s.RoomID) > 128 || !togetherRoomID.MatchString(s.RoomID) {
		return s, errMultiInvalid
	}
	if w.Interval > 0 {
		s.Beat = time.Duration(min(w.Interval, 60)) * time.Second
	}
	var people []multiPerson
	if w.Info == nil {
		w.Info = w.OtherInfo
	}
	if w.Info != nil {
		s.RoomType = int(w.Info.RoomType)
		s.Owner = int64(w.Info.Creator)
		people = w.Info.People
	}
	if w.People == nil {
		w.People = w.OtherPeople
	}
	if w.People != nil {
		if w.People.People != nil {
			people = w.People.People
		}
		s.Online = int(w.People.Count)
	}
	s.MembersKnown = people != nil
	seen := make(map[int64]bool)
	for _, u := range people {
		id := int64(u.UID)
		if id <= 0 {
			id = int64(u.UserID)
		}
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		avatar := u.Avatar
		if avatar == "" {
			avatar = u.AvatarURL
		}
		name := strings.TrimSpace(u.Nickname)
		if name == "" {
			name = "听友"
		}
		s.Members = append(s.Members, MultiMember{id, name, avatar})
		if len(s.Members) == 500 {
			break
		}
	}
	s.Online = max(s.Online, len(s.Members))
	m := w.Music
	if m == nil || m.Track == nil {
		return s, nil
	}
	p := &MultiPlayback{At: at, Version: m.Version, Force: m.Force}
	if !bytes.Equal(bytes.TrimSpace(m.Track), []byte("null")) {
		var song struct {
			ID  TogetherID      `json:"songId"`
			Biz json.RawMessage `json:"songBizId"`
			By  TogetherID      `json:"songRcmdUid"`
		}
		if json.Unmarshal(m.Track, &song) != nil || song.ID <= 0 || m.Played == nil || *m.Played < 0 || *m.Played > 86400000 || m.Duration < 0 || m.Duration > 86400000 || m.Version < 0 {
			return s, errMultiInvalid
		}
		p.Song = int64(song.ID)
		p.Occurrence = multiBizID(song.Biz)
		p.RecommendedBy = int64(song.By)
		p.Played = time.Duration(*m.Played) * time.Millisecond
		p.Duration = time.Duration(m.Duration) * time.Millisecond
	}
	seenNext := make(map[string]bool)
	for _, item := range m.Next {
		if id := multiBizID(item.Biz); id != "" && id != p.Occurrence {
			seenNext[id] = true
		}
	}
	p.Waiting = max(int(m.Waiting), len(seenNext))
	s.Playback = p
	return s, nil
}

type multiResponse struct {
	Code    int       `json:"code"`
	Message string    `json:"message"`
	Msg     string    `json:"msg"`
	Data    multiData `json:"data"`
}

type multiData struct {
	FailedCode json.RawMessage `json:"failedCode"`
	Result     *bool           `json:"result"`
	List       json.RawMessage `json:"songLists"`
	Page       json.RawMessage `json:"page"`
	After      json.RawMessage `json:"roomSongInfo"`
	Success    *bool           `json:"success"`
	Failed     string          `json:"failedMessage"`
	FailedMsg  string          `json:"failedMsg"`
	Status     string          `json:"status"`
	Room       json.RawMessage `json:"multiLtRoomSnapshot"`
	multiWire
	emptyObject bool
}

// The service can return code 200 with an explicit empty object. Keep
// that distinct from missing data, null and an unrecognized structure.
func (d *multiData) UnmarshalJSON(raw []byte) error {
	type fields multiData
	var v fields
	if err := json.Unmarshal(raw, &v); err != nil {
		return err
	}
	raw = bytes.TrimSpace(raw)
	v.emptyObject = len(raw) >= 2 && raw[0] == '{' && raw[len(raw)-1] == '}' && len(bytes.TrimSpace(raw[1:len(raw)-1])) == 0
	*d = multiData(v)
	return nil
}

// Use the signed-in account snapshot of this session, like private messages.
// Credentials cannot change underneath a delayed join or exit.
type MultiClient struct {
	uid   int64
	send  func(context.Context, string, map[string]any, any) error
	token func(context.Context) (string, error)
}

func NewMultiClient(uid int64) *MultiClient {
	session := NewPrivateMessageClient(uid)
	cookies := append([]*http.Cookie{}, session.cookies...)
	return &MultiClient{
		uid: uid,
		send: func(ctx context.Context, path string, data map[string]any, out any) error {
			return eapiSend(ctx, eapiAs{cookies: cookies}, path, data, out)
		},
		token: session.stickerCheckToken,
	}
}

func (c *MultiClient) request(ctx context.Context, action string, payload map[string]any) (multiResponse, time.Time, error) {
	return c.roomRequest(ctx, multiPath+action, payload)
}

func (c *MultiClient) roomRequest(ctx context.Context, path string, payload map[string]any) (multiResponse, time.Time, error) {
	var r multiResponse
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	start := time.Now()
	err := c.send(ctx, path, payload, &r)
	at := start.Add(time.Since(start) / 2)
	if err != nil {
		return r, at, err
	}
	if r.Code != 200 || (r.Data.Success != nil && !*r.Data.Success) {
		msg := ""
		for _, s := range []string{r.Data.Failed, r.Data.FailedMsg, r.Message, r.Msg} {
			if s != "" {
				msg = s
				break
			}
		}
		if msg == "" || msg == "success" {
			msg = r.operationFailure()
		}
		return r, at, &TogetherError{Path: path, Code: r.Code, Message: msg}
	}
	return r, at, nil
}

func (r multiResponse) room(at time.Time) (MultiSnapshot, error) {
	var w multiWire
	raw := bytes.TrimSpace(r.Data.Room)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		if r.Data.Status == "IN_ROOM" || r.Data.Status == "RECONNECT_SUCCESS" || (r.Data.Status == "" && len(raw) == 0) {
			return MultiSnapshot{}, errMultiInvalid
		}
		return MultiSnapshot{}, ErrMultiInactive
	}
	if json.Unmarshal(raw, &w) != nil {
		return MultiSnapshot{}, errMultiInvalid
	}
	if w.Interval == 0 {
		w.Interval = r.Data.Interval
	}
	return w.snapshot(at)
}

func (c *MultiClient) Status(ctx context.Context) (MultiSnapshot, error) {
	r, at, err := c.request(ctx, "status/get", map[string]any{})
	if err != nil {
		return MultiSnapshot{}, err
	}
	if r.Data.emptyObject {
		return MultiSnapshot{}, ErrMultiNoStatus
	}
	return r.room(at)
}

// Join never replaces a different active room. Confirm membership with a
// matching authoritative snapshot, even when the ACK only carried success.
func (c *MultiClient) Join(ctx context.Context, invite MultiInvite) (MultiSnapshot, error) {
	if !togetherRoomID.MatchString(invite.RoomID) || len(invite.RoomID) > 128 || !multiUID.MatchString(invite.Inviter) {
		return MultiSnapshot{}, errMultiInvite
	}
	current, err := c.Status(ctx)
	if err == nil {
		if current.RoomID != invite.RoomID {
			return MultiSnapshot{}, ErrMultiChanged
		}
		return current, nil
	}
	// With no current snapshot, the listener's explicit Join may send
	// the invitation for confirmation. Restore never reaches this path.
	if !errors.Is(err, ErrMultiInactive) && !errors.Is(err, ErrMultiNoStatus) {
		return MultiSnapshot{}, err
	}
	key, err := c.token(ctx)
	if err != nil || key == "" {
		return MultiSnapshot{}, errors.New("加入校验暂不可用，请在手机加入后点「恢复房间」")
	}
	r, at, err := c.request(ctx, "ack", map[string]any{"roomId": invite.RoomID, "inviterUid": invite.Inviter, "agree": true, "checkToken": key})
	if err != nil {
		return MultiSnapshot{}, err
	}
	if r.Data.Success == nil {
		return MultiSnapshot{}, errors.New("服务未确认加入，请点「恢复房间」核实")
	}
	s, err := r.room(at)
	if err != nil {
		s, err = c.Status(ctx)
	}
	if err != nil {
		return MultiSnapshot{}, errors.New("请点「恢复房间」再次确认入房状态")
	}
	if s.RoomID != invite.RoomID {
		return MultiSnapshot{}, ErrMultiChanged
	}
	return s, nil
}

func (c *MultiClient) Beat(ctx context.Context, id string) (MultiSnapshot, error) {
	r, at, err := c.request(ctx, "heartbeat", map[string]any{"roomId": id})
	if err != nil {
		return MultiSnapshot{}, err
	}
	if r.Data.emptyObject {
		return MultiSnapshot{}, errMultiInvalid
	}
	w := r.Data.multiWire
	if w.ID == "" {
		w.ID = id
	}
	if w.ID != id {
		return MultiSnapshot{}, ErrMultiChanged
	}
	if w.Music == nil && len(r.Data.Room) > 0 {
		s, e := r.room(at)
		if e == nil && s.RoomID != id {
			return MultiSnapshot{}, ErrMultiChanged
		}
		return s, e
	}
	return w.snapshot(at)
}

func (c *MultiClient) Leave(ctx context.Context, id string) error {
	r, _, err := c.request(ctx, "exit", map[string]any{"roomId": id, "exitType": "NORMAL_END"})
	if err != nil {
		return err
	}
	if r.Data.Success == nil {
		return errors.New("服务未确认退出，请重试")
	}
	return nil
}

func (c *MultiClient) Track(ctx context.Context, id int64) (Track, error) {
	var r struct {
		Code       int
		Songs      []Track
		Privileges []Privilege
	}
	err := c.send(ctx, "/api/v3/song/detail", map[string]any{"c": fmt.Sprintf(`[{"id":%d}]`, id)}, &r)
	if err != nil {
		return Track{}, err
	}
	if r.Code == 200 {
		withPrivileges(r.Songs, r.Privileges)
		for _, song := range r.Songs {
			if song.ID == id && song.ProgramID == 0 && song.LocalPath == "" {
				return song, nil
			}
		}
	}
	return Track{}, errors.New("暂时无法读取这首歌，等候下一首")
}
