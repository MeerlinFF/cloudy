package netease

import (
	"context"
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type MultiInvite struct{ RoomID, Inviter string }

// URL is a mobile share link. Only the two validated identifiers leave the
// room, never account cookies, request tokens or a list of recipients.
func (i MultiInvite) URL() string {
	if len(i.RoomID) > 128 || !togetherRoomID.MatchString(i.RoomID) || !multiUID.MatchString(i.Inviter) {
		return ""
	}
	return "https://st.music.163.com/listen-together/multishare/index.html?roomId=" + url.QueryEscape(i.RoomID) +
		"&inviterUid=" + url.QueryEscape(i.Inviter) + "&isFLT=false"
}

var inviteURL = regexp.MustCompile(`(?i)(?:https?|orpheus)://[^\s<>"'，。“”）【】\]\)]+`)
var multiUID = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
var errMultiInvite = errors.New("请粘贴网易云音乐「多人一起听」分享链接")
var ErrMultiShort = errors.New("需要展开网易云短链接")

func shareURL(text string) (*url.URL, error) {
	if len(text) > 16384 {
		return nil, errMultiInvite
	}
	text = html.UnescapeString(strings.ReplaceAll(text, `\&`, "&"))
	var short *url.URL
	for _, raw := range inviteURL.FindAllString(text, 8) {
		u, err := url.Parse(strings.TrimRight(raw, ".,;；！"))
		if err != nil || u.User != nil || u.Port() != "" {
			continue
		}
		if u.Scheme == "orpheus" {
			// A native mobile invitation is just text. Never start a URI
			// handler or open anything other than an allowed HTTPS redirect.
			if u.Host != "nm" || u.Path != "/multiListenTogether/joinRoom" {
				continue
			}
			q, e := url.ParseQuery(u.RawQuery)
			if e != nil || len(q["inviterId"]) != 1 || q.Has("inviterUid") {
				return nil, errMultiInvite
			}
			q.Set("inviterUid", q.Get("inviterId"))
			q.Del("inviterId")
			return &url.URL{Scheme: "https", Host: "st.music.163.com", Path: "/listen-together/multishare/index.html", RawQuery: q.Encode()}, nil
		}
		switch strings.ToLower(u.Host) {
		case "st.music.163.com":
			if strings.HasPrefix(u.Path, "/listen-together/") {
				return u, nil
			}
		case "163cn.tv", "www.163cn.tv", "music.163.com", "y.music.163.com":
			if short == nil {
				short = u
			}
		}
	}
	if short != nil {
		return short, ErrMultiShort
	}
	return nil, errMultiInvite
}

// ParseMultiInvite parses a full invitation locally.
func ParseMultiInvite(text string) (MultiInvite, error) {
	u, err := shareURL(text)
	if err != nil {
		return MultiInvite{}, err
	}
	path := strings.TrimSuffix(u.Path, "/")
	if path == "/listen-together/share" || path == "/listen-together/share/index.html" {
		return MultiInvite{}, errors.New("这是双人邀请，请从「双人一起听」加入")
	}
	if path != "/listen-together/multishare/index.html" && path != "/listen-together/multishare" {
		return MultiInvite{}, errMultiInvite
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["roomId"]) != 1 || len(q["inviterUid"]) != 1 || len(q["isFLT"]) > 1 {
		return MultiInvite{}, errMultiInvite
	}
	if q.Has("isFLT") && q.Get("isFLT") != "false" {
		return MultiInvite{}, errors.New("这是跟听链接，请分享普通多人一起听的邀请")
	}
	id, uid := q.Get("roomId"), q.Get("inviterUid")
	if len(id) > 128 || !togetherRoomID.MatchString(id) || !multiUID.MatchString(uid) {
		return MultiInvite{}, errMultiInvite
	}
	return MultiInvite{id, uid}, nil
}

// Resolve an official short share only after an explicit join. A fresh client
// carries no account cookies. Stop at the first full invitation; never open it.
func ResolveTogetherURL(ctx context.Context, text string) (string, error) {
	u, err := shareURL(text)
	client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for i := 0; err == ErrMultiShort && i < 5; i++ {
		u.Scheme = "https"
		req, e := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if e != nil {
			return "", errMultiInvite
		}
		req.Header.Set("User-Agent", "Mozilla/5.0")
		res, e := client.Do(req)
		if e != nil {
			return "", errors.New("无法展开短链接，请检查网络或粘贴完整邀请")
		}
		res.Body.Close()
		loc, e := res.Location()
		if e != nil || res.StatusCode < 300 || res.StatusCode > 399 {
			return "", errors.New("短链接未跳转到房间，请粘贴完整邀请")
		}
		u, err = shareURL(loc.String())
	}
	if err != nil {
		return "", errMultiInvite
	}
	return u.String(), nil
}
