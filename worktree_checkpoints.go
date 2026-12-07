package main

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	// checkpointsWidth is the card's width: a step's sentence fits without
	// crowding the terminal it floats over.
	checkpointsWidth float32 = 292
	// checkpointRowHeight is one stage's line. Every row is the same height
	// so the card does not jump as the operation moves from stage to stage.
	checkpointRowHeight float32 = 22
	// checkpointMotion is how long the card and each stage take to settle
	// into place. Short enough that a wait already under way never reads as
	// waiting on the motion itself.
	checkpointMotion = 180 * time.Millisecond
)

// worktreeCheckpoints draws a running pull request, merge, or conflict
// resolution as a line of checkpoints in the pane's upper right corner, over
// the terminal. Stages appear as the operation reaches them: the ones behind
// the current stage are marked off, and the current one is lit. It is on
// screen without a hover, so a wait that runs long says where it is at a
// glance; the header button keeps only the operation's name.
func (w *workspace) worktreeCheckpoints(tk tokens, p *pane) {
	// The card comes and goes with the operation, so it is made as it starts
	// and taken away as it ends, rather than left out of the tree by a test
	// the view ran once.
	ui.Show(func() bool {
		w.revision().Get()
		wt := p.Worktree
		return wt != nil && wt.busy != "" && len(wt.busySteps) > 0 && worktreeBusyLabel(wt) != ""
	}, func() {
		w.checkpointsCard(tk, p)
	})
}

// checkpointsCard is the card over the pane. It is made once as the operation
// starts and lasts while it runs: the stage it is at is read where the rows
// and the card's place show it, so a stage being reached settles what is
// already on screen instead of making the card anew.
func (w *workspace) checkpointsCard(tk tokens, p *pane) {
	// The card is a floating surface, so it takes the component's soft lift
	// rather than the chrome's flat border alone. Its fill steps off the
	// pane's paper: a card of that same paper over a pane of that same paper
	// has nothing but its hairline to exist by, which reads as a grey outline
	// rather than as a card floating over the terminal.
	shadow := alpha(s.RGB(0, 0, 0), 0.14)
	if tk.Dark {
		shadow = alpha(s.RGB(0, 0, 0), 0.42)
	}
	// The card drops into its corner, faded, as the stage's cards and the
	// drawers arrive: a merge can start the moment the menu closes, and a
	// panel that pops there reads as a redraw rather than as work beginning.
	// It leaves the same way, so the end of the operation does not erase the
	// last stage before it can be read. Height follows the rows, so a stage
	// added mid-operation grows the card instead of jumping it a line taller.
	card := ui.Column().Style(
		s.Width(checkpointsWidth), s.MaxWidth(s.Percent(94)), s.Position(s.Absolute), s.Right(8),
		// The card sits under the pane's own header, which changes with the
		// pane's style, so its place is read when it is laid out.
		s.Top(func() s.Length {
			w.revision().Get()
			return s.Px(w.paneHeaderHeight() + 6)
		}),
		s.Radius(12), s.Overflow(s.Clip), s.BorderWidth(1), s.BorderColor(tk.Border),
		s.Background(floatingFill(tk)),
		s.Shadow(s.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: 0, Color: shadow}),
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: checkpointMotion, Ease: ui.EaseOut},
			ExitDuration: 140 * time.Millisecond,
			Pose:         true,
			Opacity:      true,
			Height:       true,
		}),
		s.Enter(s.Opacity(0), s.Y(-6)),
		s.Exit(s.Opacity(0), s.Y(-4)),
	).IgnoreInput(true)
	card.Children(func() {
		w.checkpointsHead(tk, p)
		ui.Column().Style(s.Width(s.Fill), s.Padding(0, 6, 8, 6)).Children(func() {
			// Only the stages already reached are drawn, so the card grows
			// a line at a time with the operation. A stage is its own row:
			// those already drawn keep their place as the operation moves
			// on, and a stage just reached rises into its line.
			stages := ui.NewMemoFunc(func() []checkpointStage {
				w.revision().Get()
				return w.checkpointStages(p)
			}, nil)
			ui.For(stages, func(st checkpointStage) string {
				return "step-" + strconv.Itoa(int(st.step))
			}, func(st checkpointStage) {
				w.checkpointRow(tk, p, st)
			})
		})
	})
}

// checkpointStage is one stage the operation has reached: its own value, so a
// row keyed by it is made once and left in place as the operation moves on.
type checkpointStage struct {
	step  worktreeStep
	index int
	label string
}

// checkpointStages are the stages reached so far, in the operation's order.
func (w *workspace) checkpointStages(p *pane) []checkpointStage {
	wt := p.Worktree
	if wt == nil {
		return nil
	}
	at := checkpointAt(wt)
	if at < 0 {
		return nil
	}
	stages := make([]checkpointStage, 0, at+1)
	for i := 0; i <= at && i < len(wt.busySteps); i++ {
		step := wt.busySteps[i]
		stages = append(stages, checkpointStage{step: step, index: i, label: worktreeStepLabel(p, step)})
	}
	return stages
}

// checkpointAt is the stage the operation is at, or -1 when it names none of
// its own stages.
func checkpointAt(wt *paneWorktree) int {
	if wt == nil {
		return -1
	}
	for i, step := range wt.busySteps {
		if step == wt.busyAt {
			return i
		}
	}
	return -1
}

// checkpointsHead names the operation and the branch it works on.
func (w *workspace) checkpointsHead(tk tokens, p *pane) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(10, 12, 3, 12), s.Gap(7), s.Align(s.Center)).Children(func() {
		if src := iconSource("branch", colorHex(tk.MutedForeground)); src != nil {
			imageOf(src).Style(s.Width(13), s.Height(13))
		}
		ui.Text(func() string {
			w.revision().Get()
			return worktreeBusyLabel(p.Worktree)
		}).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(tk.Foreground), s.SingleLine(true), s.Shrink(1))
		ui.Show(func() bool {
			w.revision().Get()
			return p.Worktree != nil && p.Worktree.Branch != ""
		}, func() {
			ui.Text(func() string {
				w.revision().Get()
				if wt := p.Worktree; wt != nil {
					return wt.Branch + " → " + wt.Base
				}
				return ""
			}).Style(s.FontSize(11), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.Shrink(1))
		})
		ui.Spacer()
	})
}

// checkpointRow is one stage: its dot on the rail, and its name in the
// operation's own words. The dot marks the stage reached and the rows behind
// it fade and take a check, so the card reads at a glance as well as in order.
func (w *workspace) checkpointRow(tk tokens, p *pane, st checkpointStage) {
	row := ui.Row().Key("step-"+strconv.Itoa(int(st.step))).
		Style(s.Width(s.Fill), s.Height(checkpointRowHeight), s.Padding(0, 12), s.Gap(8), s.Align(s.Center),
			// A stage that has just been reached rises into its line,
			// faded, so the card grows a line instead of jumping one
			// taller.
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: checkpointMotion, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
			s.Enter(s.Opacity(0), s.Y(5)))
	row.Children(func() {
		gutter := ui.Box().Style(s.Width(12), s.Height(checkpointRowHeight))
		gutter.Children(func() {
			// The rail is drawn in halves, so the first and last
			// checkpoints end at their dot instead of running on. Both
			// halves stay in the tree and only change colour, so the line
			// grows into the stage reached instead of appearing with it.
			above := s.Transparent
			if st.index > 0 {
				above = tk.SystemAccent.Alpha(0.55)
			}
			ui.Box().Style(s.Width(1), s.Height(checkpointRowHeight/2), s.Position(s.Absolute), s.Left(5.5), s.Top(0),
				s.Background(above))
			ui.Box().Style(s.Width(1), s.Height(checkpointRowHeight/2), s.Position(s.Absolute), s.Left(5.5), s.Top(checkpointRowHeight/2),
				s.Background(func() s.Color {
					w.revision().Get()
					if st.index < checkpointAt(p.Worktree) {
						return tk.SystemAccent.Alpha(0.55)
					}
					return s.Transparent
				}),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: checkpointMotion, Ease: ui.EaseOut}, Colors: true}))
			// The reached stages are filled dots, and the current one is
			// larger and in the full accent, as the component's head is.
			// They sit on the line's ink rather than its box: a line of
			// text keeps more room below the glyphs than above them, so a
			// dot centred on the box reads high beside them. The dot eases
			// between the two sizes as its stage passes, instead of one dot
			// replacing the other.
			w.checkpointDot(tk, p, st.index)
		})
		// The current stage's label and a passed one are two keys in the
		// same line: when the operation moves on, the current label fades
		// out as the check's label fades in, rather than the words
		// replacing one another mid-sentence.
		fade := s.Of(
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 140 * time.Millisecond, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
			s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		)
		ui.Show(func() bool {
			w.revision().Get()
			return st.index < checkpointAt(p.Worktree)
		}, func() {
			ui.Text(st.label).Key("passed").
				Style(s.FontSize(11.5), s.TextColor(tk.MutedForeground), s.SingleLine(true), s.Shrink(1), fade)
			ui.Spacer()
			// The check lands with the stage it marks, rather than being
			// there the moment the stage moves on.
			ui.Text("✓").Key("check").
				Style(s.FontSize(10), s.TextColor(tk.MutedForeground.Alpha(0.8)),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: checkpointMotion, Ease: ui.EaseOut}, Pose: true, Opacity: true}),
					s.Enter(s.Opacity(0), s.Scale(0.7)))
		}, func() {
			ui.Text(st.label).Key("current").
				Style(s.FontSize(11.5), s.FontWeight(500), s.TextColor(tk.Foreground), s.SingleLine(true), s.Shrink(1), fade)
		})
	})
}

// checkpointDot is the mark one stage reached has on the rail: small and soft
// for a stage behind, larger and in the full accent for the current one, eased
// from one to the other as the stage passes.
func (w *workspace) checkpointDot(tk tokens, p *pane, index int) {
	size := func() float32 {
		w.revision().Get()
		if index == checkpointAt(p.Worktree) {
			return 8
		}
		return 6
	}
	ui.Box().Style(
		s.Position(s.Absolute),
		s.Width(func() s.Length { return s.Px(size()) }),
		s.Height(func() s.Length { return s.Px(size()) }),
		s.Radius(func() float32 { return size() / 2 }),
		s.Left(func() s.Length { return s.Px(6 - size()/2) }),
		s.Top(func() s.Length { return s.Px(12.5 - size()/2) }),
		s.Background(func() s.Color {
			w.revision().Get()
			if index == checkpointAt(p.Worktree) {
				return tk.SystemAccent
			}
			return tk.SystemAccent.Alpha(0.6)
		}),
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: checkpointMotion, Ease: ui.EaseOut},
			Colors:    true,
			Position:  true,
			Width:     true,
			Height:    true,
			Radius:    true,
		}),
	)
}
