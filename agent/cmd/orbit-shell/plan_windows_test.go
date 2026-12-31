// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// The time of TestInstalledSlow. installed-slow.sh runs it twice, two styles each, and both have to end within its check's 2400 s, the builds
// included; -test.timeout ends a run after 1380 s without putting anything back. So a run has a time of its own, and each style a share of it.
const (
	slowWhole = 18 * time.Minute
	slowEnd   = 90 * time.Second         // of that: quit, the user's style, a start
	slowClose = 20 * time.Second         // of a style's share: the quit after it
	slowRound = 13 * time.Second         // an opening whose every wait runs out
	restFor   = 125 * time.Second        // one whole minute of the clock at least
	restMost  = 3                        // measurements at rest, the lowest decides
	restApart = 40 * time.Second         // they overlap: each begins so long after the one before
	slowLeast = restFor + 90*time.Second // no style is begun with less
)

// slowPlan shares the time among the styles.
type slowPlan struct {
	now    func() time.Time
	end    time.Time
	left   int       // styles that haven't begun
	begun  time.Time // of the style that runs
	share  time.Duration
	until  time.Time
	waited map[string]time.Duration
}

// room says whether something that takes d still fits in the style's share, with what comes after it.
func (l *slowPlan) room(d time.Duration) bool { return !l.now().Add(d + slowClose).After(l.until) }

// wait is within for something that is waited for, and adds up how long each took.
func (l *slowPlan) wait(what string, d time.Duration, within func(time.Duration) bool) bool {
	from := l.now()
	defer func() { l.waited[what] += l.now().Sub(from) }()
	return within(d)
}

func (l *slowPlan) longest() string {
	what, most := "nothing that is waited for", time.Duration(0)
	for w, d := range l.waited {
		if d > most {
			what, most = w, d
		}
	}
	return fmt.Sprintf("%s (%v)", what, most.Round(time.Second))
}

// next gives the next style its share, from now on. why says that it isn't enough to begin.
func (l *slowPlan) next() (why string) {
	l.begun = l.now()
	l.share = l.end.Sub(l.begun) / time.Duration(max(1, l.left))
	l.left--
	l.until, l.waited = l.begun.Add(l.share), map[string]time.Duration{}
	if l.share < slowLeast {
		return fmt.Sprintf("not begun: only %v are left for it", l.share.Round(time.Second))
	}
	return ""
}

type slowSteps struct {
	begin func()
	round func(i int)
	rest  func(k int) (over bool) // the k-th measurement at rest; true: over the limit, a further one may be lower
}

// run does a style's steps within its share. why says what kept it from being done, "" nothing did.
func (l *slowPlan) run(s slowSteps) (rests int, why string) {
	so := func() time.Duration { return l.now().Sub(l.begun).Round(time.Second) }
	s.begin()
	const rounds = slowOpens + 4
	for i := range rounds {
		if !l.room(slowRound + restFor) {
			return 0, fmt.Sprintf("given up after %v of its %v, with %d of %d openings done: the rest and the measurement at rest don't fit any more. The longest wait was for %s",
				so(), l.share.Round(time.Second), i, rounds, l.longest())
		}
		s.round(i)
	}
	for k := range restMost {
		need := restFor
		if k > 0 {
			need = restApart
		}
		if !l.room(need) {
			if k == 0 {
				return 0, fmt.Sprintf("the openings took %v of its %v: no time is left to measure it at rest. The longest wait was for %s", so(), l.share.Round(time.Second), l.longest())
			}
			break // the lowest so far is judged
		}
		rests++
		if !s.rest(k) {
			break
		}
	}
	return rests, ""
}

// Both runs of installed-slow.sh fit with every style measured three times at rest, and a style that is stuck takes nothing from the others.
func TestSlowPlanFits(t *testing.T) {
	begun := time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)
	const start, usual, baseline, quit = 18 * time.Second, 4500 * time.Millisecond, 160 * time.Second, 10 * time.Second // the longest seen here
	type style struct {
		round, quit time.Duration
		rests       int
		over        bool // at rest it is over the limit every time
	}
	whole := func(t *testing.T, styles []style) (took time.Duration, why []string) {
		now := begun.Add(baseline)
		l := &slowPlan{now: func() time.Time { return now }, end: begun.Add(slowWhole - slowEnd), left: len(styles)}
		for i, s := range styles {
			from, share := now, l.end.Sub(now)/time.Duration(l.left)
			rounds := 0
			if w := l.next(); w != "" {
				t.Fatalf("style %d: %s", i, w)
			}
			rests, w := l.run(slowSteps{
				begin: func() { now = now.Add(start) },
				round: func(int) {
					rounds++
					l.wait("the style to go back", 5*time.Second, func(time.Duration) bool { now = now.Add(s.round); return true })
				},
				rest: func(k int) bool {
					if now = now.Add(restApart); k == 0 {
						now = now.Add(restFor - restApart)
					}
					return s.over
				},
			})
			now = now.Add(s.quit)
			why = append(why, w)
			if rests != s.rests || w == "" && rounds != slowOpens+4 {
				t.Errorf("style %d: %d measurements at rest, want %d; %d openings; %q", i, rests, s.rests, rounds, w)
			}
			if took := now.Sub(from); s.quit <= slowClose && took > share {
				t.Errorf("style %d takes %v of its %v", i, took, share)
			}
		}
		if now.After(begun.Add(slowWhole)) {
			t.Errorf("it is over after %v, more than %v", now.Sub(begun), slowWhole)
		}
		return now.Sub(begun), why
	}
	good, repeats := style{usual, quit, 1, false}, style{usual, quit, restMost, true}

	took, why := whole(t, []style{repeats, repeats})
	if strings.Join(why, "") != "" {
		t.Errorf("every style repeats: %q", why)
	}
	const builds, end = 120 * time.Second, 25 * time.Second
	if all := 2 * (took + end + builds); all > 2400*time.Second {
		t.Errorf("both runs take %v", all)
	}
	whole(t, []style{good, good})

	stuck := style{slowRound, quit, 0, false}
	if _, why = whole(t, []style{stuck, repeats}); why[1] != "" {
		t.Errorf("after a style that is stuck: %q", why[1])
	}
	for _, x := range []string{"given up after", "openings done", "the style to go back"} {
		if !strings.Contains(why[0], x) {
			t.Errorf("a style that is stuck says %q, without %q", why[0], x)
		}
	}
	whole(t, []style{stuck, stuck})
	hangs := stuck
	hangs.quit = 65 * time.Second // Orbithread's own longest
	whole(t, []style{hangs, hangs})

	// Too slow for the repeats, not for the first one: that is judged.
	if _, why = whole(t, []style{{7 * time.Second, quit, 1, true}, repeats}); strings.Join(why, "") != "" {
		t.Errorf("no time for the repeats: %q", why)
	}
	if slowWhole+slowEnd > 1380*time.Second {
		t.Errorf("-test.timeout ends it before its own time is up")
	}
}

// ---- slowing a process down, and not a moment longer than it is there --------------------------------------

// whileSlow starts a process and runs use while it is slowed down (if slow). However use ends, also by Fatal, the process is asked to quit first and
// the slowing ends after that; it returns when the slowing thread is gone. What didn't quit is ended by slowDown's job.
func whileSlow(slow bool, start func() uint32, quit func(), use func(pid uint32)) (err error) {
	done := make(chan struct{})
	var gone <-chan struct{}
	defer func() {
		if close(done); gone != nil {
			select {
			case <-gone:
			case <-time.After(10 * time.Second):
				panic("the thread that slows a process down doesn't end")
			}
		}
	}()
	defer quit()
	pid := start()
	if slow {
		if gone, err = slowDown(int(pid), done); err != nil {
			return err
		}
	}
	use(pid)
	return nil
}

const sleeperEnv = "ORBIT_SHELL_TEST_SLEEPS"

// A process of the test's own: it says that it runs, and ends with its input.
func TestMain(m *testing.M) {
	if os.Getenv(sleeperEnv) != "" {
		time.AfterFunc(time.Minute, func() { os.Exit(3) })
		fmt.Println("here")
		io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func sleeper(t *testing.T) (c *exec.Cmd, ended <-chan struct{}) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c = exec.Command(exe)
	c.Env = append(os.Environ(), sleeperEnv+"=1")
	if _, err = c.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	if l, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(l) != "here" {
		t.Fatalf("it says %q, %v", l, err)
	}
	over := make(chan struct{})
	go func() { c.Wait(); close(over) }()
	t.Cleanup(func() { c.Process.Kill(); <-over })
	return c, over
}

func closes(c <-chan struct{}, d time.Duration) bool {
	select {
	case <-c:
		return true
	case <-time.After(d):
		return false
	}
}

// The slowing thread takes a whole processor at the highest priority. After a style that failed it went on through all the others.
func TestSlowDownEnds(t *testing.T) {
	for name, c := range map[string]struct {
		use, quit func()
		starts    bool
	}{
		"the style fails":            {runtime.Goexit, func() {}, true}, // as t.Fatal does
		"it fails, and so does quit": {runtime.Goexit, runtime.Goexit, true},
		"it is done":                 {func() {}, func() {}, true},
		"it doesn't start":           {func() { t.Error("used without a start") }, func() {}, false},
	} {
		t.Run(name, func(t *testing.T) {
			p, ended := sleeper(t)
			quits, back := 0, make(chan struct{})
			go func() {
				defer close(back)
				whileSlow(true, func() uint32 {
					if !c.starts {
						runtime.Goexit()
					}
					return uint32(p.Process.Pid)
				}, func() {
					if quits++; closes(ended, 0) {
						t.Error("it was ended before it was asked to quit")
					}
					c.quit()
				}, func(uint32) {
					if slowThreads.Load() != 1 {
						t.Errorf("%d threads slow it down", slowThreads.Load())
					}
					time.Sleep(50 * time.Millisecond)
					c.use()
				})
			}()
			if !closes(back, 15*time.Second) {
				t.Fatal("it doesn't come back")
			}
			if n := slowThreads.Load(); n != 0 || quits != 1 {
				t.Errorf("%d threads are left, asked to quit %d times", n, quits)
			}
			if c.starts && !closes(ended, 5*time.Second) { // it never quit by itself here
				t.Error("the process is left behind")
			}
		})
	}
	t.Run("the process ends by itself", func(t *testing.T) {
		p, ended := sleeper(t)
		gone, err := slowDown(p.Process.Pid, nil) // nobody will say done
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
		p.Process.Kill()
		if !closes(ended, 5*time.Second) || !closes(gone, 5*time.Second) {
			t.Error("the thread goes on without its process")
		}
	})
}

// Orbithread without the shell is measured in the same efficiency mode as with it: the shell alone turns that on (ORBIT_GLASS_SLOW), and in it
// the same work takes more of the processor's time.
func TestBaselineIsThrottled(t *testing.T) {
	p, _ := sleeper(t)
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(h)
	if err := throttle(uint32(p.Process.Pid)); err != nil {
		t.Fatal(err)
	}
	if c, err := windows.GetPriorityClass(h); err != nil || c != windows.IDLE_PRIORITY_CLASS {
		t.Errorf("its priority is %#x, %v", c, err)
	}
	if on, err := throttles(h); err != nil || on&1 == 0 {
		t.Errorf("Windows has it at full speed: %#x, %v", on, err)
	}
}

// ---- at rest -----------------------------------------------------------------------------------------------

type cpuAt struct {
	at  time.Time
	cpu time.Duration
}

// cpuBetween is what a process took (% of one core) from about from until about to, and when exactly that was.
func cpuBetween(seen []cpuAt, from, to time.Time) (percent float64, a, b time.Time, err error) {
	i, j := -1, -1
	for k, s := range seen {
		if i < 0 && !s.at.Before(from) {
			i = k
		}
		if j < 0 && !s.at.Before(to) {
			j = k
		}
	}
	if i < 0 || j <= i {
		return 0, a, b, fmt.Errorf("the process wasn't watched from %v to %v", from, to)
	}
	for k := i; k <= j; k++ {
		if s := seen[k]; s.cpu <= 0 || k > i && s.cpu < seen[k-1].cpu { // Windows says nothing of one that is gone
			return 0, a, b, fmt.Errorf("the process ended while it was measured")
		}
	}
	a, b = seen[i].at, seen[j].at
	return 100 * float64(seen[j].cpu-seen[i].cpu) / float64(b.Sub(a)), a, b, nil
}

func TestCPUBetween(t *testing.T) {
	at := func(s float64) time.Time { return time.Unix(1000, 0).Add(time.Duration(s * float64(time.Second))) }
	var seen []cpuAt
	cpu := time.Second
	for s := range 200 { // 2 % of a core, but 50 % from 20 to 30 s
		seen = append(seen, cpuAt{at(float64(s)), cpu})
		if cpu += 20 * time.Millisecond; s >= 20 && s < 30 {
			cpu += 480 * time.Millisecond
		}
	}
	first, a, b, err := cpuBetween(seen, at(0), at(125))
	second, _, _, err2 := cpuBetween(seen, at(40), at(165))
	if err != nil || err2 != nil || first < 5.8 || first > 5.9 || second < 1.99 || second > 2.01 || a != at(0) || b != at(125) {
		t.Errorf("%.2f %% and %.2f %%, from %v to %v, %v, %v", first, second, a, b, err, err2)
	}
	if _, _, _, err := cpuBetween(seen, at(100), at(225)); err == nil {
		t.Error("a time that wasn't watched has a number")
	}
	seen[60].cpu = 0
	if _, _, _, err := cpuBetween(seen, at(40), at(165)); err == nil {
		t.Error("a process that ended has a number")
	}
}
