package tui

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// 滚轮每格滚动的行数。
const wheelStep = 3

// 滚轮滚动不一下跳到位，而是分几帧滑过去：每帧走完剩下距离的 scrollEase（至少一行），
// 一格三行大约两三帧走完。连续快速滚动时目标位置累加，画面一直平滑地追着它，不会一顿一顿地整块跳。
const (
	scrollFrame = 16 * time.Millisecond
	scrollEase  = 0.5
)

// scrollTickMsg 驱动下一帧滚动动画。gen 对不上的是被新动画取代的旧帧，直接丢掉。
type scrollTickMsg struct{ gen int }

// wheel 处理一格滚轮：把目标位置挪 n 行，没在滑动时开始滑动。第一帧当场走，不等下一帧，手感才跟手。
func (m *Model) wheel(n int) tea.Cmd {
	if !m.scrolling {
		m.scrollTarget = m.vp.YOffset()
	}
	m.scrollTarget = min(max(m.scrollTarget+n, 0), m.maxOffset())
	if m.scrolling {
		return nil // 已经在滑动，下一帧会朝新目标走
	}
	if m.scrollTarget == m.vp.YOffset() {
		return nil // 已经在顶部或底部
	}
	m.scrolling = true
	m.scrollGen++
	return m.scrollStep()
}

// scrollStep 往目标走一帧，没到就约好下一帧。
func (m *Model) scrollStep() tea.Cmd {
	cur := m.vp.YOffset()
	d := m.scrollTarget - cur
	if d == 0 {
		m.scrolling = false
		return nil
	}
	step := max(int(float64(abs(d))*scrollEase+0.5), 1)
	if d < 0 {
		step = -step
	}
	m.vp.SetYOffset(cur + step)
	m.syncFollow()
	// 被夹住（内容变短）或已经到了：停下。
	if m.vp.YOffset() == cur || m.vp.YOffset() == m.scrollTarget {
		m.scrolling = false
		return nil
	}
	gen := m.scrollGen
	return tea.Tick(scrollFrame, func(time.Time) tea.Msg { return scrollTickMsg{gen} })
}

// stopScroll 停下滚动动画。键盘翻页、拖选自动滚动这类直接定位的操作先调它，免得动画把位置又拉回去。
func (m *Model) stopScroll() { m.scrolling = false }

func (m *Model) maxOffset() int { return max(m.vp.TotalLineCount()-m.vp.Height(), 0) }

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// scrollBy 直接滚动对话区，n > 0 向下、n < 0 向上，并同步“是否跟随底部”。
func (m *Model) scrollBy(n int) {
	m.stopScroll()
	if n > 0 {
		m.vp.ScrollDown(n)
	} else if n < 0 {
		m.vp.ScrollUp(-n)
	}
	m.syncFollow()
}

func (m *Model) scrollPage(down bool) {
	m.stopScroll()
	if down {
		m.vp.PageDown()
	} else {
		m.vp.PageUp()
	}
	m.syncFollow()
}

func (m *Model) scrollTop() {
	m.stopScroll()
	m.vp.GotoTop()
	m.syncFollow()
}

func (m *Model) scrollBottom() {
	m.stopScroll()
	m.vp.GotoBottom()
	m.syncFollow()
}

// syncFollow 根据当前位置决定是否自动跟随：回到底部即恢复跟随，并清除“有新内容”。
func (m *Model) syncFollow() {
	m.follow = m.vp.AtBottom()
	if m.follow {
		m.unseen = false
	}
}

// scrollKey 处理滚动相关的按键，返回是否已处理。
// 方向键、Home、End 只在输入框为空时用于滚动，否则仍交给输入框移动光标。
func (m *Model) scrollKey(k string) bool {
	switch k {
	case "pgup":
		m.scrollPage(false)
	case "pgdown":
		m.scrollPage(true)
	case "ctrl+up":
		m.scrollBy(-1)
	case "ctrl+down":
		m.scrollBy(1)
	case "ctrl+home":
		m.scrollTop()
	case "ctrl+end":
		m.scrollBottom()
	case "up", "down", "home", "end":
		if m.in.Value() != "" {
			return false
		}
		switch k {
		case "up":
			m.scrollBy(-1)
		case "down":
			m.scrollBy(1)
		case "home":
			m.scrollTop()
		case "end":
			m.scrollBottom()
		}
	default:
		return false
	}
	return true
}
