package netease

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Business IDs identify an individual recommendation and can be wider than
// int64. Keep the original decimal representation all the way to the server.
func multiBizID(raw json.RawMessage) string {
	id := strings.Trim(string(bytes.TrimSpace(raw)), "\"")
	if !multiUID.MatchString(id) {
		return ""
	}
	return id
}

func (r multiResponse) operationFailure() string {
	for _, text := range []string{r.Data.Failed, r.Data.FailedMsg, r.Message, r.Msg} {
		if s := strings.TrimSpace(text); s != "" && !strings.EqualFold(s, "success") && !strings.Contains(s, "://") && !strings.ContainsAny(s, "{}") {
			if len([]rune(s)) > 48 {
				return string([]rune(s)[:48]) + "…"
			}
			return s
		}
	}
	code := strings.Trim(string(r.Data.FailedCode), "\"")
	switch code {
	case "MULTI_SONG_NOT_SATISFIED":
		return "这首歌暂不支持多人一起听，请换一首"
	case "", "0", "null":
		return "网易云未确认操作，请先同步房间"
	}
	if _, e := strconv.ParseInt(code, 10, 32); e == nil {
		return fmt.Sprintf("房间未接受操作（%s），请检查权限和待播列表", code)
	}
	return "房间未接受操作，请检查权限或换一首歌"
}

// Create only requests an invitation-only friends room. Do not automatically
// invite anyone, switch rooms, or retry a write after an ambiguous response.
func (c *MultiClient) Create(ctx context.Context, song int64) (MultiSnapshot, error) {
	if song <= 0 || c.uid <= 0 {
		return MultiSnapshot{}, errors.New("请登录并选择一首网易云歌曲")
	}
	_, err := c.Status(ctx)
	if err == nil {
		return MultiSnapshot{}, ErrMultiChanged
	}
	if !errors.Is(err, ErrMultiInactive) && !errors.Is(err, ErrMultiNoStatus) {
		return MultiSnapshot{}, err
	}
	key, err := c.token(ctx)
	if err != nil || key == "" {
		return MultiSnapshot{}, errors.New("建房校验暂不可用，请稍后再试")
	}
	if ctx.Err() != nil {
		return MultiSnapshot{}, ctx.Err()
	}
	r, at, err := c.roomRequest(ctx, multiRoot+"room/create", map[string]any{
		"type": 1, "songId": song, "groupIds": "[]", "inviteUids": "[]", "checkToken": key,
	})
	if err != nil {
		var service *TogetherError
		if errors.As(err, &service) {
			return MultiSnapshot{}, err
		}
		return MultiSnapshot{}, errors.New("建房结果未知，请先点「恢复房间」核实")
	}
	if r.Data.Success == nil || (r.Data.Result != nil && !*r.Data.Result) {
		return MultiSnapshot{}, errors.New("建房未确认，请先点「恢复房间」核实")
	}
	s, err := r.room(at)
	if err != nil {
		// Some responses only acknowledge creation. Recover only a room
		// attributed to this account or the ID returned with that ACK.
		s, err = c.Status(ctx)
		if err != nil || (s.Owner != c.uid && r.Data.ID != s.RoomID) {
			return MultiSnapshot{}, errors.New("建房已提交，请点「恢复房间」确认")
		}
	}
	if (r.Data.ID != "" && r.Data.ID != s.RoomID) || (s.Owner != 0 && s.Owner != c.uid) {
		return MultiSnapshot{}, ErrMultiChanged
	}
	if s.RoomType != 0 && s.RoomType != 1 {
		return MultiSnapshot{}, errors.New("返回的房间并非私密好友房，请在手机上确认房间状态")
	}
	s.Owner = c.uid
	return s, nil
}

type MultiOperation int

const (
	MultiRecommend MultiOperation = 1
	MultiUpvote    MultiOperation = 2
	MultiNext      MultiOperation = 4
	MultiRemove    MultiOperation = 7
)

// Cursor identifies the displayed page to recheck before removing a request.
type MultiCommand struct {
	Kind          MultiOperation
	Song          int64
	BizID, Cursor string
}

func (c *MultiClient) verifyTarget(ctx context.Context, room string, cmd MultiCommand) error {
	s, err := c.Status(ctx)
	if errors.Is(err, ErrMultiNoStatus) && ctx.Err() == nil {
		s, err = c.Beat(ctx, room)
	}
	if err != nil {
		return err
	}
	if s.RoomID != room {
		return ErrMultiChanged
	}
	p := s.Playback
	switch cmd.Kind {
	case MultiNext:
		if p == nil || p.Song != cmd.Song || p.Occurrence != cmd.BizID {
			return errors.New("房间已经换歌，请同步后再切歌")
		}
	case MultiRemove, MultiUpvote:
		if p == nil || p.Song > 0 && (p.Occurrence == "" || p.Occurrence == cmd.BizID) {
			return errors.New("无法确认歌曲仍在待播，请刷新列表")
		}
		page, e := c.Queue(ctx, room, cmd.Cursor)
		if e != nil {
			return e
		}
		for _, row := range page.Songs {
			if row.Song != cmd.Song || row.BizID != cmd.BizID {
				continue
			}
			if cmd.Kind == MultiRemove && (row.By <= 0 || row.By != c.uid) {
				return errors.New("只能撤回自己推荐的歌曲")
			}
			if cmd.Kind == MultiUpvote && row.Upvoted {
				return errors.New("已经顶过这首歌")
			}
			return nil
		}
		return errors.New("待播列表有变化，请刷新后重试")
	}
	return nil
}

// Operate accepts only a fixed set of explicit room actions. A skip is a
// request for NetEase to authorize, never an instruction to advance locally.
func (c *MultiClient) Operate(ctx context.Context, room string, cmd MultiCommand) (*MultiPlayback, error) {
	if c.uid <= 0 || len(room) > 128 || !togetherRoomID.MatchString(room) || cmd.Song <= 0 {
		return nil, errMultiInvalid
	}
	switch cmd.Kind {
	case MultiRecommend:
		cmd.BizID = "0"
	case MultiNext, MultiUpvote, MultiRemove:
		if !multiUID.MatchString(cmd.BizID) {
			return nil, errors.New("缺少歌曲的播放编号，请重新同步")
		}
	default:
		return nil, errors.New("不支持该房间操作")
	}
	key, err := c.token(ctx)
	if err != nil || key == "" {
		return nil, errors.New("房间操作校验暂不可用，请稍后再试")
	}
	if err := c.verifyTarget(ctx, room, cmd); err != nil {
		return nil, err
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	r, at, err := c.request(ctx, "song/operate", map[string]any{
		"roomId": room, "songId": cmd.Song, "bizId": cmd.BizID, "operate": int(cmd.Kind), "checkToken": key,
	})
	if err != nil {
		var service *TogetherError
		if errors.As(err, &service) {
			return nil, err
		}
		return nil, errors.New("操作结果未知，请同步房间后再决定是否重试")
	}
	code := strings.Trim(string(r.Data.FailedCode), "\"")
	ok := code == "0"
	if (cmd.Kind == MultiUpvote || cmd.Kind == MultiRemove) && (code == "" || code == "null") {
		ok = r.Data.Result != nil && *r.Data.Result
	}
	if !ok || (r.Data.Result != nil && !*r.Data.Result) {
		return nil, errors.New(r.operationFailure())
	}
	if r.Data.ID != "" && r.Data.ID != room {
		return nil, ErrMultiChanged
	}
	// An accepted command doesn't guarantee a switch. Only an actual
	// playback snapshot may advance the player. A poll follows in either case.
	var after multiSongInfo
	if len(r.Data.After) > 0 && json.Unmarshal(r.Data.After, &after) == nil && after.Version > 0 {
		if s, e := (multiWire{ID: room, Music: &after}).snapshot(at); e == nil {
			return s.Playback, nil
		}
	}
	return nil, nil
}

type MultiQueueItem struct {
	Song, By                               int64
	BizID, Title, Artist, Nickname, Cursor string
	Upvoted                                bool
	Votes                                  int
}
type MultiQueuePage struct {
	Songs []MultiQueueItem
	Next  string
}

func (c *MultiClient) Queue(ctx context.Context, room, cursor string) (MultiQueuePage, error) {
	var result MultiQueuePage
	if len(room) > 128 || !togetherRoomID.MatchString(room) || len(cursor) > 2048 {
		return result, errMultiInvalid
	}
	page, _ := json.Marshal(struct {
		Size   int    `json:"size"`
		Cursor string `json:"cursor"`
	}{20, cursor})
	r, _, err := c.request(ctx, "wait/song/list", map[string]any{"roomId": room, "page": string(page)})
	if err != nil {
		return result, err
	}
	if r.Data.ID != "" && r.Data.ID != room {
		return result, ErrMultiChanged
	}
	var rows []struct {
		By   TogetherID `json:"rcmdUid"`
		Name string     `json:"nickname"`
		Up   bool       `json:"uped"`
		Info struct {
			Song   TogetherID      `json:"resourceId"`
			Biz    json.RawMessage `json:"bizId"`
			Title  string          `json:"title"`
			Artist json.RawMessage `json:"artistName"`
			Up     *bool           `json:"uped"`
			Votes  TogetherID      `json:"upCnt"`
		} `json:"songInfo"`
	}
	if json.Unmarshal(r.Data.List, &rows) != nil || rows == nil || len(rows) > 200 {
		return result, errors.New("待播列表暂时不可用，请刷新")
	}
	var meta struct {
		More   bool   `json:"more"`
		Cursor string `json:"cursor"`
	}
	if len(r.Data.Page) > 0 {
		if json.Unmarshal(r.Data.Page, &meta) != nil || (meta.More && (meta.Cursor == "" || meta.Cursor == cursor || len(meta.Cursor) > 2048)) {
			return result, errors.New("待播列表分页异常，请刷新")
		}
		if meta.More {
			result.Next = meta.Cursor
		}
	}
	for _, row := range rows {
		i := row.Info
		biz := multiBizID(i.Biz)
		if i.Song <= 0 || biz == "" {
			return MultiQueuePage{}, errors.New("待播条目缺少歌曲编号，请刷新")
		}
		var artists []string
		artist := ""
		if json.Unmarshal(i.Artist, &artists) == nil {
			artist = strings.Join(artists, " / ")
		} else {
			_ = json.Unmarshal(i.Artist, &artist)
		}
		if i.Up != nil {
			row.Up = *i.Up
		}
		if strings.TrimSpace(i.Title) == "" {
			i.Title = "未命名歌曲"
		}
		result.Songs = append(result.Songs, MultiQueueItem{
			Song: int64(i.Song), By: int64(row.By), BizID: biz, Title: i.Title, Artist: artist,
			Nickname: row.Name, Upvoted: row.Up, Votes: int(i.Votes), Cursor: cursor,
		})
	}
	return result, nil
}
