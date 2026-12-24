package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"netease-music-mygo/internal/netease"
)

func (a *app) multiPickerPanel(c *ui.Context, ink paneInk, p *multiPicker) {
	m := &a.multi
	title, sub, commit := "选歌建房", "选好第一首歌，建房后可以复制邀请发给好友。", "创建好友房"
	busy, issue := m.busy, m.issue
	blocked := false
	if r := m.room; r != nil {
		title, sub, commit = "推歌到房间", "推荐的歌曲会进入房间待播列表，所有人都能看到。", "确认推歌"
		busy, issue = r.actions.busy, r.actions.issue
		blocked = r.reconnecting
		if blocked {
			issue = "正在重连，请稍后再推歌"
		}
	}
	disabled := busy != ""
	back := func() {
		if disabled {
			return
		}
		a.dismissMultiPicker()
		m.issue = ""
		if m.room != nil {
			m.room.actions.issue = ""
		}
	}
	dialogHeader(c, ink, title, sub, func() { a.together.open = false })
	ui.Column(c.Key("body")).Padding(0, 24, 0, 24).Gap(10).Children(func() {
		ui.Row(c.Key("search")).AlignItems(ui.Center).Gap(8).Height(42).Radius(14).PaddingX(12).Background(ink.hover).Children(func() {
			ui.Icon(c, iconSearch).Size(16, 16).TextColor(ink.muted).Shrink(0)
			input := ui.TextInputBase(c.Key("query"), &p.query).AutoFocus().Grow(1).MinWidth(0).FontSize(13).Placeholder("输入歌名或歌手，按回车搜索").Label("搜索房间歌曲").Disabled(disabled)
			if input.Changed() {
				a.resetMultiSearch(p)
				p.song = netease.Track{}
			}
			if p.query != "" && iconButton(c.Key("clear"), iconX, 14, ink.muted, "清空搜索").Clicked() && !disabled {
				p.query = ""
				p.song = netease.Track{}
				a.resetMultiSearch(p)
			}
			off := disabled || p.cancel != nil || strings.TrimSpace(p.query) == ""
			if clicked := settingAction(c.Key("search-go"), ink, a.pal.accent, "搜索", nil, off, false).Label("搜索候选歌曲").Clicked(); (clicked || input.Submitted()) && !off {
				a.searchMulti(p)
			}
		})
		rows, caption := p.recent, "我的播放列表"
		if p.searched {
			rows, caption = p.results, "搜索结果"
		}
		if p.cancel != nil {
			caption, rows = "正在搜索…", nil
		}
		if p.issue != "" {
			caption = p.issue
		}
		if len(rows) == 0 && !p.searched && p.cancel == nil && p.issue == "" {
			caption = "搜索一首歌，或回到歌单右键选歌。"
		}
		ui.Text(c, caption).FontSize(12).TextColor(ink.muted).PaddingX(4)
		if len(rows) > 0 {
			ui.Scroll(c.Key("songs").Key(p.gen)).MaxHeight(185).Gap(2).Children(func() {
				for i, song := range rows {
					line := c.Key(i)
					button := ui.ButtonBase(line).Radius(14).Height(44).PaddingX(10).Gap(10).AlignItems(ui.Center).Label("选择 " + song.Name).FocusRing(false).Disabled(disabled)
					bg := ui.Transparent
					selected := p.song.ID == song.ID
					if selected {
						bg = a.pal.accent.Alpha(.1)
					} else if button.Hovered() {
						bg = ink.hover
					}
					button.Background(button.AnimateColor("bg", bg, motionHover))
					button.Children(func() {
						ui.Icon(line, iconNote).Size(16, 16).Shrink(0).TextColor(ink.muted)
						ui.Text(line, song.Name).Grow(1).Shrink(1).MinWidth(0).FontSize(13.5).FontWeight(500).SingleLine()
						ui.Text(line, song.ArtistNames()).Shrink(1).MaxWidth(126).MinWidth(0).FontSize(12).TextColor(ink.muted).SingleLine()
						if selected {
							ui.Icon(line, iconCheck).Size(16, 16).TextColor(a.pal.accent).Shrink(0)
						}
					})
					if button.Clicked() && !disabled {
						p.song = song
						m.issue = ""
						if m.room != nil {
							m.room.actions.issue = ""
						}
					}
				}
			})
		}
		menuLine(c.Key("line"), ink)
		name, artist := "请选择一首网易云歌曲", "只会提交选中的歌曲"
		if validMultiSong(p.song) {
			name, artist = p.song.Name, p.song.ArtistNames()
		}
		a.multiSelected(c.Key("selected"), ink, name, artist)
		if disabled {
			ui.Text(c, busy).FontSize(12).TextColor(ink.muted)
		} else if issue != "" {
			ui.Text(c, issue).FontSize(12).LineHeight(1.4).TextColor(dangerColor)
		}
	})
	dialogFooter(c, func() {
		if ui.Button(c.Key("back"), "返回").Disabled(disabled).Clicked() {
			back()
		}
		if m.room == nil && issue != "" && !disabled {
			if ui.Button(c.Key("restore"), "恢复房间").Clicked() {
				back()
				a.multiJoin(true)
				return
			}
		}
		off := disabled || blocked || !validMultiSong(p.song) || p.cancel != nil
		if primaryButton(c.Key("confirm"), commit, iconHeadset, a.pal, off).Clicked() && !off {
			a.submitMultiSong(p)
		}
	})
}

func (a *app) multiSelected(c *ui.Context, ink paneInk, name, artist string) {
	ui.Row(c).Padding(12).Gap(12).AlignItems(ui.Center).Radius(14).Background(a.pal.accent.Alpha(.09)).Children(func() {
		ui.Icon(c, iconNote).Size(20, 20).TextColor(a.pal.accent).Shrink(0)
		ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Text(c, name).FontSize(14).FontWeight(700).SingleLine()
			if artist != "" {
				ui.Text(c, artist).FontSize(12).TextColor(ink.muted).SingleLine()
			}
		})
	})
}

func (a *app) multiConfirmPanel(c *ui.Context, ink paneInk, r *multiRoom, d *multiConfirmation) {
	title, sub, button := "请求切到下一首？", "切歌会影响房间内所有人，能否切歌由网易云决定。", "确认切歌"
	what := "正在播放"
	if d.cmd.Kind == netease.MultiRemove {
		title, sub, button = "撤回这首歌？", "只撤回你选中的这次推荐，不影响其他听友的推歌。", "确认撤回"
		what = "我的推荐"
	}
	back := func() { r.actions.confirm = nil }
	dialogHeader(c, ink, title, sub, back)
	ui.Column(c).Padding(0, 28, 0, 28).Children(func() {
		a.multiSelected(c, ink, d.title, what)
		if r.reconnecting {
			ui.Text(c, "正在重连，请稍后重试").FontSize(12).TextColor(ink.muted)
		}
	})
	dialogFooter(c, func() {
		if ui.Button(c.Key("cancel"), "取消").Clicked() {
			back()
		}
		if dangerButton(c.Key("go"), button, nil, r.reconnecting).Clicked() && !r.reconnecting {
			a.operateMulti(d.cmd)
		}
	})
}

func (a *app) multiQueueView(c *ui.Context, ink paneInk, r *multiRoom, disabled bool) {
	q := &r.actions.queue
	disabled = disabled || q.cancel != nil || r.reconnecting
	ui.Scroll(c.Key("list")).MaxHeight(177).Gap(2).Children(func() {
		if len(q.songs) == 0 {
			text := "还没有待播歌曲，推一首给大家听吧"
			if q.cancel != nil {
				text = "正在读取待播列表…"
			} else if q.issue != "" {
				text = "未能读取待播列表"
			} else if q.next != "" {
				text = "本页没有待播歌曲"
			}
			ui.Text(c, text).Padding(14, 4).FontSize(12.5).TextColor(ink.muted)
		}
		for i, item := range q.songs {
			row := c.Key(item.BizID)
			ui.Row(row).Height(54).PaddingX(4).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(row, fmt.Sprintf("%02d", i+1)).FontSize(11.5).TextColor(ink.faint).Shrink(0)
				mine := a.profile != nil && item.By == a.profile.UserID && item.By > 0
				who := item.Nickname
				if mine {
					who = "我"
				} else if who == "" {
					who = "听友"
				}
				sub := who + " 推荐"
				if item.Artist != "" {
					sub = item.Artist + "  ·  " + sub
				}
				ui.Column(row).Grow(1).Shrink(1).MinWidth(0).Gap(4).Children(func() {
					ui.Text(row, item.Title).SingleLine().FontSize(13.5).FontWeight(600)
					ui.Text(row, sub).SingleLine().FontSize(11.5).TextColor(ink.muted)
				})
				label := "顶歌"
				if item.Upvoted {
					label = "已顶"
				}
				if item.Votes > 0 {
					label += fmt.Sprintf(" %d", item.Votes)
				}
				if item.Upvoted {
					ui.Row(row.Key("voted")).Gap(4).PaddingX(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Icon(row, iconCheck).Size(13, 13).TextColor(ink.muted)
						ui.Text(row, label).FontSize(12).TextColor(ink.muted).SingleLine()
					})
				} else if settingAction(row.Key("vote"), ink, a.pal.accent, label, nil, disabled, false).Clicked() && !disabled {
					a.queueMultiAction(item, false)
				}
				if mine && settingAction(row.Key("remove"), ink, a.pal.accent, "撤回", nil, disabled, true).Clicked() && !disabled {
					a.queueMultiAction(item, true)
				}
			})
		}
		if q.next != "" {
			if settingAction(c.Key("more"), ink, a.pal.accent, "加载更多", nil, q.cancel != nil, false).Clicked() && q.cancel == nil {
				a.loadMultiQueue(true)
			}
		}
	})
}
