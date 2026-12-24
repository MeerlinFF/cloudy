package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
)

// On a narrow page the top strip has room for the headset while every
// remaining slot on the bar is needed for the transport or song controls.
func (a *app) multiAtTop(c *ui.Context) bool {
	w, _ := c.Size()
	return w-a.sideWidth(w) < 670
}

func (a *app) multiButtonWidth(wide bool) float32 {
	if a.multi.room != nil {
		return 54
	}
	if wide {
		return 104
	}
	return 34
}

func (a *app) multiButton(c *ui.Context, accent ui.Color, wide bool) {
	r := a.multi.room
	label := "多人一起听"
	if r != nil {
		label += " · " + r.online()
	}
	b := ui.ButtonBase(c).Width(a.multiButtonWidth(wide)).Height(32).Radius(999).Gap(4).Center().Shrink(0).Label(label).Tooltip(label).FocusRing(false)
	ink, bg := accent, accent.Alpha(.11)
	if b.Hovered() {
		bg = ink.Alpha(.18)
	}
	b.Background(b.AnimateColor("bg", bg, motionHover))
	a.pressPose(b, .96)
	b.Children(func() {
		ui.Icon(c, iconHeadset).Size(18, 18).TextColor(ink)
		if r != nil {
			count := fmt.Sprint(r.count)
			if r.count == 0 {
				count = "…"
			} else if r.count > 99 {
				count = "99+"
			}
			ui.Text(c, count).FontSize(11.5).FontWeight(700).TextColor(ink)
		} else if wide {
			ui.Text(c, "多人一起听").FontSize(12).FontWeight(600).TextColor(ink)
		}
	})
	if b.Clicked() {
		a.growFrom("together", b, 999)
		a.openMulti()
	}
}

func (a *app) multiPanel(c *ui.Context, ink paneInk) {
	m := &a.multi
	if p := m.picker; p != nil {
		a.multiPickerPanel(c.Key("picker"), ink, p)
		return
	}
	if r := m.room; r != nil {
		if d := r.actions.confirm; d != nil {
			a.multiConfirmPanel(c.Key("confirm"), ink, r, d)
			return
		}
		a.multiRoomPanel(c.Key("room"), ink, r)
		return
	}
	closePanel := func() { a.together.open = false }
	signed := a.profile != nil
	sub := "开一个好友房，或粘贴好友的网易云多人邀请。"
	if !signed {
		sub = "用网易云音乐 App 扫码后，即可建房或加入好友的房间。"
	}
	dialogHeader(c, ink, "多人一起听", sub, closePanel)
	if !signed {
		ui.Column(c.Key("intro")).Padding(0, 28, 0, 28).Children(func() {
			ui.Row(c).Radius(14).Gap(12).Padding(14).AlignItems(ui.Center).Background(a.pal.accent.Alpha(.1)).Children(func() {
				ui.Icon(c, iconHeadset).Size(24, 24).TextColor(a.pal.accent).Shrink(0)
				ui.Column(c).Grow(1).Shrink(1).Gap(4).Children(func() {
					ui.Text(c, "Cloudy Multi P3 · 独立测试版").FontSize(13).FontWeight(700)
					ui.Text(c, "登录信息单独保存。登录后再点耳机图标。").FontSize(12).LineHeight(1.4).TextColor(ink.muted)
				})
			})
		})
		dialogFooter(c, func() {
			if ui.Button(c.Key("close"), "稍后").Clicked() {
				closePanel()
			}
			if primaryButton(c.Key("login"), "扫码登录", nil, a.pal, false).Clicked() {
				closePanel()
				a.openLogin()
			}
		})
		return
	}
	disabled := m.busy != "" || a.together.busy != ""
	canJoin, submit := false, false
	ui.Column(c.Key("join")).Padding(0, 28, 0, 28).Gap(10).Children(func() {
		ui.Row(c.Key("host")).Padding(12).Radius(14).Gap(10).AlignItems(ui.Center).Background(a.pal.accent.Alpha(.09)).Children(func() {
			ui.Icon(c, iconHeadset).Size(21, 21).Shrink(0).TextColor(a.pal.accent)
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, "创建好友房").FontSize(14).FontWeight(700)
				ui.Text(c, "仅通过邀请加入，关闭陌生人匹配").SingleLine().FontSize(12).TextColor(ink.muted)
			})
			if settingAction(c.Key("pick"), ink, a.pal.accent, "选歌建房", nil, disabled, false).Clicked() && !disabled {
				a.chooseMultiSong(nil)
			}
		})
		menuLine(c.Key("host-line"), ink)
		ui.Row(c.Key("link-box")).AlignItems(ui.Center).Gap(8).Height(42).Radius(14).PaddingX(12).Background(ink.hover).Children(func() {
			ui.Icon(c, iconLink).Size(16, 16).TextColor(ink.muted).Shrink(0)
			in := ui.TextInputBase(c.Key("link"), &m.link).AutoFocus().Grow(1).MinWidth(0).FontSize(13).Placeholder("粘贴多人邀请链接或分享文字").Label("多人邀请链接")
			if in.Changed() {
				m.issue = ""
			}
			submit = in.Submitted()
			if strings.TrimSpace(m.link) == "" {
				if settingAction(c.Key("paste"), ink, a.pal.accent, "粘贴", nil, disabled, false).Clicked() {
					m.issue = ""
					if data, err := mygo.Clipboard.ReadFormat(transfer.Text); err == nil && len(data) < 16384 {
						m.link = string(data)
					}
					if strings.TrimSpace(m.link) == "" {
						m.issue = "请先复制好友发来的邀请"
					}
				}
			} else if iconButton(c.Key("clear"), iconX, 14, ink.muted, "清空邀请").Clicked() && !disabled {
				m.link, m.issue = "", ""
			}
		})
		hint := "已在手机上加入？点「恢复房间」接着听。"
		if strings.TrimSpace(m.link) != "" {
			_, err := netease.ParseMultiInvite(m.link)
			switch err {
			case nil:
				hint, canJoin = "已识别普通多人邀请，点击「加入房间」继续。", true
			case netease.ErrMultiShort:
				hint, canJoin = "检测到短链接，点击「加入房间」后核对类型。", true
			default:
				hint = err.Error()
			}
		}
		if submit && !disabled && canJoin {
			a.multiJoin(false)
		}
		if m.busy != "" {
			ui.Text(c, m.busy).FontSize(12.5).TextColor(ink.muted)
		} else if m.issue != "" {
			ui.Text(c, m.issue).FontSize(12.5).LineHeight(1.4).TextColor(dangerColor)
		} else {
			ui.Text(c, hint).FontSize(12).LineHeight(1.4).TextColor(ink.muted)
		}
		menuLine(c.Key("sep"), ink)
		ui.Text(c, "暂停只影响本机，退出房间后会恢复原播放列表。").FontSize(12).LineHeight(1.4).TextColor(ink.muted)
	})
	dialogFooter(c, func() {
		if ui.Button(c.Key("restore"), "恢复房间").Disabled(disabled).Clicked() && !disabled {
			a.multiJoin(true)
		}
		if primaryButton(c.Key("enter"), "加入房间", iconHeadset, a.pal, disabled || !canJoin).Clicked() && canJoin && !disabled {
			a.multiJoin(false)
		}
	})
}

func (a *app) multiRoomPanel(c *ui.Context, ink paneInk, r *multiRoom) {
	m := &a.multi
	x := &r.actions
	disabled := m.busy != "" || x.busy != ""
	head := "多人一起听"
	switch r.roomType {
	case 1:
		head += " · 好友房"
	case 2, 3:
		head += " · 公开房"
	}
	dialogHeader(c, ink, head, r.online()+" · "+a.multiStatus(), func() { a.together.open = false })
	ui.Column(c.Key("body")).Padding(0, 24, 0, 24).Gap(10).Children(func() {
		ui.Row(c.Key("now")).Radius(14).Padding(12).Gap(10).Background(a.pal.accent.Alpha(.1)).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, iconHeadset).Size(22, 22).TextColor(a.pal.accent).Shrink(0)
			name, artist := "等待房间播放", "跟随房间切歌"
			if tr := a.pl.Current(); tr != nil {
				name, artist = tr.Name, tr.ArtistNames()
				if r.music != nil && r.music.RecommendedBy > 0 {
					for _, member := range r.members {
						if member.ID == r.music.RecommendedBy {
							artist += "  ·  " + member.Nickname + " 推荐"
							break
						}
					}
				}
			} else if r.music != nil && r.music.Song > 0 {
				name = "正在读取歌曲…"
			}
			ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, name).FontSize(14).FontWeight(700).SingleLine()
				ui.Text(c, artist).FontSize(12).TextColor(ink.muted).SingleLine()
			})
			label, icon := "本机暂停", iconPause
			if r.paused {
				label, icon = "恢复跟听", iconPlay
			}
			if settingAction(c.Key("toggle"), ink, a.pal.accent, label, icon, disabled, false).Clicked() && !disabled {
				a.toggleMulti()
			}
		})
		ui.Row(c.Key("actions")).AlignItems(ui.Center).Gap(8).Children(func() {
			if ui.Button(c.Key("invite"), "复制邀请").Disabled(m.busy != "").Clicked() && m.busy == "" {
				a.copyMultiInvitation()
			}
			if primaryButton(c.Key("pick"), "推歌", iconPlus, a.pal, disabled).Clicked() && !disabled {
				a.chooseMultiSong(nil)
			}
			ui.Box(c).Grow(1)
			off := disabled || r.reconnecting || r.music == nil || r.music.Song <= 0
			if settingAction(c.Key("next"), ink, a.pal.accent, "请求切歌", nil, off, false).Clicked() && !off {
				a.askMultiNext()
			}
		})
		ui.Row(c.Key("tabs")).AlignItems(ui.Center).Gap(6).Children(func() {
			if a.segmentedControl(c.Key("view"), &x.tab, []string{"在线成员", "待播列表"}, true, nil) {
				x.issue, x.notice = "", ""
				if x.tab == 1 {
					a.loadMultiQueue(false)
				}
			}
			ui.Box(c).Grow(1)
			if x.tab == 0 {
				if settingAction(c.Key("sync"), ink, a.pal.accent, "重新同步", nil, m.busy != "", false).Clicked() && m.busy == "" {
					a.refreshMulti()
				}
			} else {
				q := &x.queue
				count := len(q.songs)
				if r.music != nil && (q.next != "" || q.at.IsZero()) {
					count = max(count, r.music.Waiting)
				}
				if count > 0 {
					ui.Text(c, fmt.Sprintf("%d 首", count)).FontSize(12).TextColor(ink.muted).SingleLine()
				}
				if settingAction(c.Key("reload"), ink, a.pal.accent, "刷新", nil, disabled || q.cancel != nil, false).Clicked() && !disabled && q.cancel == nil {
					x.issue, x.notice = "", ""
					a.loadMultiQueue(false)
				}
			}
		})
		if x.tab == 1 {
			a.multiQueueView(c.Key("queue"), ink, r, disabled)
		} else {
			ui.Scroll(c.Key("members")).MaxHeight(4*36 + 3*2).Gap(2).Children(func() {
				for _, member := range r.members {
					ui.Row(c.Key(member.ID)).Height(36).AlignItems(ui.Center).Gap(10).PaddingX(4).Children(func() {
						if member.Avatar != "" {
							a.avatar(c, member.Avatar, 28, ink.hover)
						} else {
							ui.Box(c).Size(28, 28).Radius(999).Center().Shrink(0).Background(a.pal.accent.Alpha(.11)).Children(func() {
								for _, ch := range strings.TrimSpace(member.Nickname) {
									ui.Text(c, string(ch)).FontWeight(600).FontSize(12.5).TextColor(a.pal.accent)
									break
								}
							})
						}
						ui.Text(c, member.Nickname).Grow(1).Shrink(1).MinWidth(0).SingleLine().FontSize(13)
						if member.ID == r.owner {
							ui.Text(c, "房主").FontSize(11.5).TextColor(a.pal.accent)
						}
						if a.profile != nil && member.ID == a.profile.UserID {
							ui.Text(c, "我").FontSize(11.5).TextColor(ink.muted)
						}
					})
				}
				if len(r.members) == 0 || r.count > len(r.members) {
					msg := "等待房间返回成员资料"
					if n := r.count - len(r.members); n > 0 {
						msg = fmt.Sprintf("另有 %d 位听友，等待资料更新", n)
					}
					ui.Text(c, msg).FontSize(12).TextColor(ink.muted).Padding(6)
				}
			})
		}
		menuLine(c.Key("sep"), ink)
		msg, color := "收起后继续跟听。退出房间会恢复之前的播放列表。", ink.muted
		switch {
		case m.issue != "":
			msg, color = m.issue, dangerColor
		case m.busy != "":
			msg = m.busy
		case x.busy != "":
			msg = x.busy
		case x.issue != "":
			msg, color = x.issue, dangerColor
		case x.tab == 1 && x.queue.issue != "":
			msg, color = x.queue.issue, dangerColor
		case x.notice != "":
			msg, color = x.notice, a.pal.accent
		case x.tab == 1:
			msg = "按房间返回的顺序播放。你可以撤回自己的推荐。"
		}
		ui.Text(c, msg).FontSize(12).TextColor(color).LineHeight(1.4)
	})
	dialogFooter(c, func() {
		if m.issue != "" && !disabled {
			if ui.Button(c.Key("detach"), "仅断开本机").Clicked() {
				a.finishMulti("本机已断开，账号可能仍在房间")
			}
		}
		if ui.Button(c.Key("collapse"), "收起").Clicked() {
			a.together.open = false
		}
		if dangerButton(c.Key("leave"), "退出房间", iconSignOut, disabled).Clicked() && !disabled {
			a.leaveMulti()
		}
	})
}
