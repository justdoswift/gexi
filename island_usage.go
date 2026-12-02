package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/justdoswift/gexi/locales"
)

// The usage island shows the quotas of the coding plans added in Settings ›
// Usage. Each account is one of the known kinds — OpenCode Go, Ollama Cloud,
// Vercel AI Gateway's Token Pass, OpenKodo — read through that provider's own
// usage API with the account's key, or a custom endpoint that returns gexi's
// usage JSON.

// usageWindow is one quota window of a provider: a percentage used, and when
// it resets. A dollar window also carries what was used of its allowance.
// StartsAt is the period's start whenever its length is known — a month, or a
// rolling 5h/7d window — so the island can compare the spend with the time
// elapsed. Without it a window has no even burn, and no pace.
type usageWindow struct {
	Label    string
	Used     float64 // percent, 0..100
	StartsAt time.Time
	ResetsAt time.Time
	HasMoney bool
	UsedUSD  float64
	LimitUSD float64
}

// usageProvider is one provider's snapshot. Err is why the last read failed,
// kept beside the last good windows so a network hiccup does not blank the
// island.
type usageProvider struct {
	ID      string
	Kind    string
	Name    string
	Plan    string
	Windows []usageWindow
	Balance string
	Err     string
	At      time.Time
}

// remaining is the share of the window still unspent: what is left, not how
// fast it is being used.
func (w usageWindow) remaining() float64 {
	left := 100 - w.Used
	if left < 0 {
		return 0
	}
	return left
}

// worst is the window closest to its limit: the one with the least left.
func (p usageProvider) worst() (usageWindow, bool) {
	var worst usageWindow
	found := false
	for _, w := range p.Windows {
		if !found || w.remaining() < worst.remaining() {
			worst, found = w, true
		}
	}
	return worst, found
}

// monthly is the plan's month window: the allowance that resets on the
// billing cycle rather than the rolling 5h/7d ones.
func (p usageProvider) monthly() (usageWindow, bool) {
	for _, w := range p.Windows {
		if w.Label == "Month" || w.Label == "Token Pass" {
			return w, true
		}
	}
	return usageWindow{}, false
}

// window is the window a plan's row shows: the one the user picked, or the
// fullest one when they have not picked yet or it is gone.
func (p usageProvider) window(label string) (usageWindow, bool) {
	if label != "" {
		for _, w := range p.Windows {
			if w.Label == label {
				return w, true
			}
		}
	}
	return p.worst()
}

// headline is the window whose remainder the resting band and the menu show:
// the month window when there is one, the fullest window otherwise.
func (p usageProvider) headline() (usageWindow, bool) {
	if w, ok := p.monthly(); ok {
		return w, true
	}
	return p.worst()
}

// pace is how far ahead of or behind the window's even burn the plan is, in
// percentage points of the limit: the share that should be used by now minus
// the share used. Positive means room to spare, negative means over pace. A
// window with no start has no even burn to compare with, so it has no pace:
// its share left is not its pace.
func (w usageWindow) pace() (value float64, ok bool) {
	if w.StartsAt.IsZero() || w.ResetsAt.IsZero() {
		return 0, false
	}
	span := w.ResetsAt.Sub(w.StartsAt)
	if span <= 0 {
		return 0, false
	}
	elapsed := time.Since(w.StartsAt).Seconds() / span.Seconds()
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed > 1 {
		elapsed = 1
	}
	return 100*elapsed - w.Used, true
}

// paceText is the window's room to spare or its overage against an even burn,
// as a percentage of the limit, or that it is on pace. Empty when the window
// has no start and so no pace.
func paceText(w usageWindow) string {
	value, ok := w.pace()
	if !ok {
		return ""
	}
	if value > -1 && value < 1 {
		return locales.IslandOnPace()
	}
	over := value < 0
	if over {
		value = -value
	}
	text := fmt.Sprintf("%.0f%%", value)
	if over {
		return locales.IslandOverPace(text)
	}
	return locales.IslandRemaining(text)
}

// leftText is the share of the window still unspent.
func leftText(w usageWindow) string {
	return locales.IslandLeft(formatPercent(w.remaining()))
}

// paceValue is the window's pace as a bare percentage, without the word that
// says whether it is spare or over: the resting band colours it instead.
func paceValue(w usageWindow) string {
	value, ok := w.pace()
	if !ok {
		return ""
	}
	if value < 0 {
		value = -value
	}
	return fmt.Sprintf("%.0f%%", value)
}

// shownProviders leaves out the plans with nothing to show: one that is not
// signed in, or whose read failed before it had any numbers, would only take
// a row for an error. A plan with numbers keeps them through a failed read.
func shownProviders(in []usageProvider) []usageProvider {
	out := in[:0:0]
	for _, p := range in {
		if len(p.Windows) > 0 || p.Balance != "" {
			out = append(out, p)
		}
	}
	return out
}

const (
	// usageMoveBy is how far a window's used share has to climb past its
	// high-water mark to count as spend. A balance that reports a rounded or
	// cached number bounces by a point or two between reads; a turn of an
	// agent moves a plan by more than this.
	usageMoveBy = 1.0
	// usageHoldFor is how long a plan keeps the band after its last spend
	// when another plan is spending: the other has to keep growing while
	// this one stands still before the band moves.
	usageHoldFor = 25 * time.Second
	// usageResetBy is how far below its mark a window has to fall to be taken
	// as rolled over rather than as the same window bouncing.
	usageResetBy = 10.0
)

// usageStore fetches the providers off the UI thread and keeps the last
// snapshot for the island to draw.
type usageStore struct {
	mu        sync.Mutex
	providers []usageProvider
	at        time.Time
	loading   bool
	changed   func()
	// moved is when each plan last spent: the read that saw a window's used
	// share climb past its high-water mark marks the account, so the resting
	// band can follow the plan an agent is calling right now.
	moved map[string]time.Time
	// active is the plan the resting band follows. It changes only when
	// another plan has spent while this one has not, so a turn's gaps do not
	// hand the band over and back.
	active string
	// seen is the highest share each plan has reported per window. A read
	// counts as spend only when it climbs past that mark, so a provider whose
	// number bounces between reads — a balance or a rounded share — cannot
	// take the band back and forth.
	seen map[string]map[string]float64
	// accounts reads the extra accounts from the settings, so one added in
	// Settings is picked up on the next refresh.
	accounts func() []usageAccount
}

func (s *usageStore) snapshot() ([]usageProvider, time.Time, bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]usageProvider, len(s.providers))
	copy(out, s.providers)
	return out, s.at, s.loading, s.active
}

// refresh starts a read unless one is already running.
func (s *usageStore) refresh() {
	s.mu.Lock()
	if s.loading {
		s.mu.Unlock()
		return
	}
	s.loading = true
	s.mu.Unlock()

	go func() {
		var accounts []usageAccount
		if s.accounts != nil {
			accounts = s.accounts()
		}
		providers := fetchUsages(accounts)
		s.mu.Lock()
		// The plan that spent since the last read is the one an agent is
		// using. A read only counts when a window climbs past the highest
		// share seen for it, so a number that bounces cannot take the band
		// back and forth; a window that drops well below its mark has rolled
		// over, and the new window starts a fresh one.
		now := time.Now()
		if s.seen == nil {
			s.seen = map[string]map[string]float64{}
		}
		if s.moved == nil {
			s.moved = map[string]time.Time{}
		}
		for _, p := range providers {
			marks := s.seen[p.ID]
			if marks == nil {
				marks = map[string]float64{}
				s.seen[p.ID] = marks
			}
			if noteSpend(marks, p) {
				s.moved[p.ID] = now
			}
		}
		s.active = pickActive(s.active, providers, s.moved, now)
		s.providers = providers
		s.at = time.Now()
		s.loading = false
		changed := s.changed
		s.mu.Unlock()
		if changed != nil {
			changed()
		}
	}()
}

// noteSpend folds one read into a plan's high-water marks and reports
// whether it spent: a window climbed past its mark by more than usageMoveBy.
// A window that fell well below its mark rolled over, and the new window
// takes the mark where it starts.
func noteSpend(marks map[string]float64, p usageProvider) bool {
	moved := false
	for _, w := range p.Windows {
		high, ok := marks[w.Label]
		switch {
		case !ok:
			marks[w.Label] = w.Used
		case w.Used < high-usageResetBy:
			marks[w.Label] = w.Used
		case w.Used > high+usageMoveBy:
			marks[w.Label] = w.Used
			moved = true
		}
	}
	return moved
}

// pickActive is the plan the resting band follows. The plan that spent most
// recently takes it, but a plan holds it while it keeps spending: another
// takes the band only once this one has been quiet for usageHoldFor, so the
// gaps inside a turn — reading, typing, waiting on the model — do not hand
// it over. Once nothing has spent for islandActiveFor, no plan is active and
// the band goes back to warning about the plan closest to its limit.
func pickActive(current string, ps []usageProvider, moved map[string]time.Time, now time.Time) string {
	var best string
	var bestAt time.Time
	for _, p := range ps {
		at, ok := moved[p.ID]
		if !ok || (best != "" && !at.After(bestAt)) {
			continue
		}
		best, bestAt = p.ID, at
	}
	if best == "" || now.Sub(bestAt) > islandActiveFor {
		return ""
	}
	if current == best {
		return current
	}
	if current != "" {
		for _, p := range ps {
			if p.ID != current {
				continue
			}
			if at, ok := moved[current]; ok && now.Sub(at) < usageHoldFor {
				return current
			}
			break
		}
	}
	return best
}

// refreshIfStale reads again only when the last read is a minute old. The
// island calls it as the pointer opens it, so passing over the notch a few
// times does not hammer the providers.
func (s *usageStore) refreshIfStale() {
	s.mu.Lock()
	stale := time.Since(s.at) >= time.Minute
	s.mu.Unlock()
	if stale {
		s.refresh()
	}
}

// fetchUsages reads every provider at once: one slow endpoint does not hold
// the other back.
func fetchUsages(accounts []usageAccount) []usageProvider {
	type result struct {
		at  int
		one usageProvider
	}
	var fetchers []func() usageProvider
	for i, a := range accounts {
		a, id, name := a, accountID(a, i), accountName(a, i)
		fetchers = append(fetchers, func() usageProvider {
			return fetchAccount(a, id, name)
		})
	}
	ch := make(chan result, len(fetchers))
	for i, fetch := range fetchers {
		go func(i int, fetch func() usageProvider) {
			ch <- result{i, fetch()}
		}(i, fetch)
	}
	out := make([]usageProvider, len(fetchers))
	for range fetchers {
		r := <-ch
		out[r.at] = r.one
	}
	return out
}

const usageUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"

var usageHTTP = &http.Client{Timeout: 20 * time.Second}

func getUsageJSON(url, key string, out any) error {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", usageUserAgent)
	resp, err := usageHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("not signed in")
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("unreadable response: %w", err)
	}
	return nil
}

// OpenCode Go

type opencodeUsageResponse struct {
	Usage struct {
		Rolling usageMeter `json:"rolling"`
		Weekly  usageMeter `json:"weekly"`
		Monthly usageMeter `json:"monthly"`
	} `json:"usage"`
}

type usageMeter struct {
	Status   string  `json:"status"`
	Percent  float64 `json:"percent"`
	ResetsAt string  `json:"resetsAt"`
}

func fetchOpenCodeUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp opencodeUsageResponse
	if err := getUsageJSON("https://opencode.ai/zen/go/v1/usage", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	add := func(label string, m usageMeter, span time.Duration) {
		if m.Status == "" && m.Percent == 0 && m.ResetsAt == "" {
			return
		}
		w := usageWindow{
			Label:    label,
			Used:     nonNegative(m.Percent),
			ResetsAt: parseUsageTime(m.ResetsAt),
		}
		// A rolling window's period runs back from its reset, so its start
		// is known even though the API only reports the reset.
		if !w.ResetsAt.IsZero() && span > 0 {
			w.StartsAt = w.ResetsAt.Add(-span)
		}
		if label == "Month" && !w.ResetsAt.IsZero() {
			w.StartsAt = w.ResetsAt.AddDate(0, -1, 0)
		}
		p.Windows = append(p.Windows, w)
	}
	add("5h", resp.Usage.Rolling, 5*time.Hour)
	add("7d", resp.Usage.Weekly, 7*24*time.Hour)
	add("Month", resp.Usage.Monthly, 0)
	if len(p.Windows) == 0 {
		p.Err = "no usage windows"
	}
	return p
}

// Ollama Cloud

type ollamaBalanceResponse struct {
	Included  *ollamaIncluded `json:"included"`
	Purchased *struct {
		BalanceUSD float64 `json:"balance_usd"`
	} `json:"purchased"`
}

type ollamaIncluded struct {
	BalanceUSD   float64        `json:"balance_usd"`
	AllowanceUSD float64        `json:"allowance_usd"`
	Period       *ollamaPeriod  `json:"period"`
	Session      *ollamaPercent `json:"session"`
	Weekly       *ollamaPercent `json:"weekly"`
}

type ollamaPeriod struct {
	From  string `json:"from"`
	Until string `json:"until"`
}

type ollamaPercent struct {
	Remaining float64 `json:"remaining_percent"`
	ResetsAt  string  `json:"resets_at"`
}

func fetchOllamaUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	if key == "" {
		p.Err = "no API key"
		return p
	}
	var resp ollamaBalanceResponse
	if err := getUsageJSON("https://ollama.com/api/balance", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	if inc := resp.Included; inc != nil {
		if inc.Session != nil || inc.Weekly != nil {
			if inc.Session != nil {
				resets := parseUsageTime(inc.Session.ResetsAt)
				w := usageWindow{
					Label:    "5h",
					Used:     nonNegative(100 - inc.Session.Remaining),
					ResetsAt: resets,
				}
				if !resets.IsZero() {
					w.StartsAt = resets.Add(-5 * time.Hour)
				}
				p.Windows = append(p.Windows, w)
			}
			if inc.Weekly != nil {
				resets := parseUsageTime(inc.Weekly.ResetsAt)
				w := usageWindow{
					Label:    "7d",
					Used:     nonNegative(100 - inc.Weekly.Remaining),
					ResetsAt: resets,
				}
				if !resets.IsZero() {
					w.StartsAt = resets.Add(-7 * 24 * time.Hour)
				}
				p.Windows = append(p.Windows, w)
			}
		} else if inc.AllowanceUSD > 0 {
			used := inc.AllowanceUSD - inc.BalanceUSD
			if used < 0 {
				used = 0
			}
			w := usageWindow{
				Label:    "Month",
				Used:     nonNegative(used / inc.AllowanceUSD * 100),
				HasMoney: true,
				UsedUSD:  used,
				LimitUSD: inc.AllowanceUSD,
			}
			if inc.Period != nil {
				w.ResetsAt = parseUsageTime(inc.Period.Until)
				w.StartsAt = parseUsageTime(inc.Period.From)
			}
			p.Windows = append(p.Windows, w)
		}
	}
	if resp.Purchased != nil && resp.Purchased.BalanceUSD > 0 {
		p.Balance = fmt.Sprintf("$%.2f credit", resp.Purchased.BalanceUSD)
	}
	if len(p.Windows) == 0 && p.Balance == "" {
		p.Err = "no usage"
	}
	return p
}

func parseUsageTime(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, strings.TrimSpace(s))
	return t
}

// rollingReset is when the oldest spend of a rolling window ages out.
func rollingReset(oldest string, span time.Duration) time.Time {
	t := parseUsageTime(oldest)
	if t.IsZero() {
		return time.Time{}
	}
	return t.Add(span)
}

// rollingPeriod is a rolling window's start and reset: the oldest spend in it
// marks the start, and the reset is one span later.
func rollingPeriod(oldest string, span time.Duration) (time.Time, time.Time) {
	t := parseUsageTime(oldest)
	if t.IsZero() {
		return time.Time{}, time.Time{}
	}
	return t, t.Add(span)
}

// Vercel AI Gateway

// vercelTokenPassUSD is the monthly Token Pass allowance: $150 of credit.
const vercelTokenPassUSD = 150

type vercelCreditsResponse struct {
	Balance   string `json:"balance"`
	TotalUsed string `json:"total_used"`
	TokenPass *struct {
		Remaining string `json:"remaining"`
		ResetsAt  string `json:"resets_at"`
	} `json:"token_pass"`
}

func fetchVercelUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp vercelCreditsResponse
	if err := getUsageJSON("https://ai-gateway.vercel.sh/v1/credits", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	if tp := resp.TokenPass; tp != nil {
		if remaining, err := strconv.ParseFloat(tp.Remaining, 64); err == nil && remaining >= 0 {
			used := vercelTokenPassUSD - remaining
			if used < 0 {
				used = 0
			}
			w := usageWindow{
				Label:    "Token Pass",
				Used:     nonNegative(used / vercelTokenPassUSD * 100),
				HasMoney: true,
				UsedUSD:  used,
				LimitUSD: vercelTokenPassUSD,
				ResetsAt: parseUsageTime(tp.ResetsAt),
			}
			if !w.ResetsAt.IsZero() {
				w.StartsAt = w.ResetsAt.AddDate(0, -1, 0)
			}
			p.Windows = append(p.Windows, w)
		}
	}
	if balance, err := strconv.ParseFloat(resp.Balance, 64); err == nil && balance > 0 {
		p.Balance = fmt.Sprintf("$%.2f credit", balance)
	}
	if len(p.Windows) == 0 && p.Balance == "" {
		p.Err = "no usage"
	}
	return p
}

// OpenKodo

type openKodoUsageResponse struct {
	Plan      string  `json:"plan"`
	Email     string  `json:"email"`
	Cost5h    float64 `json:"cost_5h_micros"`
	Cost7d    float64 `json:"cost_7d_micros"`
	Included  float64 `json:"credits_included_micros"`
	Per5h     float64 `json:"credits_per_5h_micros"`
	PerWeek   float64 `json:"credits_per_week_micros"`
	Remaining float64 `json:"credits_remaining_micros"`
	PeriodEnd string  `json:"period_end"`
	Oldest5h  string  `json:"oldest_5h"`
	Oldest7d  string  `json:"oldest_7d"`
}

func fetchOpenKodoUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp openKodoUsageResponse
	if err := getUsageJSON("https://api.openkodo.dev/api/plugin/usage", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	p.Plan = resp.Plan
	add := func(label string, used, limit float64, starts, resets time.Time) {
		if limit <= 0 {
			return
		}
		if used < 0 {
			used = 0
		}
		p.Windows = append(p.Windows, usageWindow{
			Label:    label,
			Used:     nonNegative(used / limit * 100),
			StartsAt: starts,
			ResetsAt: resets,
			HasMoney: true,
			UsedUSD:  used,
			LimitUSD: limit,
		})
	}
	monthEnd := parseUsageTime(resp.PeriodEnd)
	var monthStart time.Time
	if !monthEnd.IsZero() {
		monthStart = monthEnd.AddDate(0, -1, 0)
	}
	start5, reset5 := rollingPeriod(resp.Oldest5h, 5*time.Hour)
	start7, reset7 := rollingPeriod(resp.Oldest7d, 7*24*time.Hour)
	add("5h", resp.Cost5h/1e6, resp.Per5h/1e6, start5, reset5)
	add("7d", resp.Cost7d/1e6, resp.PerWeek/1e6, start7, reset7)
	add("Month", (resp.Included-resp.Remaining)/1e6, resp.Included/1e6, monthStart, monthEnd)
	if len(p.Windows) == 0 {
		p.Err = "no usage windows"
	}
	return p
}

func nonNegative(v float64) float64 {
	if v < 0 {
		return 0
	}
	return v
}

// usageAccount is one usage source added in Settings: a second OpenCode or
// Vercel Token Pass, or a custom endpoint that speaks gexi's usage JSON.
type usageAccount struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
	Key   string `json:"key"`
	// URL is the custom endpoint: GET with the key as a Bearer token, and a
	// body of {"plan": "...", "windows": [{"label", "used", "starts_at",
	// "resets_at"}]}.
	URL string `json:"url,omitempty"`
}

// accountID names an account's provider. It is the account's own ID, so the
// resting band's pinned plan keeps pointing at it across edits.
func accountID(a usageAccount, i int) string {
	if a.ID != "" {
		return a.ID
	}
	return fmt.Sprintf("%s-%d", a.Kind, i+1)
}

// accountName is the account's label, or its kind when it has none.
func accountName(a usageAccount, i int) string {
	if a.Label != "" {
		return a.Label
	}
	return accountKindName(a.Kind)
}

func accountKindName(kind string) string {
	switch kind {
	case "opencode":
		return "OpenCode"
	case "ollama":
		return "Ollama"
	case "vercel":
		return "Vercel"
	case "openkodo":
		return "OpenKodo"
	case "deepseek":
		return "DeepSeek"
	case "commandcode":
		return "Command Code"
	case "custom":
		return "Custom"
	}
	return kind
}

func accountPlan(kind string) string {
	switch kind {
	case "opencode":
		return "Go"
	case "ollama":
		return "Cloud"
	case "vercel":
		return "Token Pass"
	case "deepseek":
		return "Balance"
	case "commandcode":
		return ""
	case "custom":
		return "Custom"
	}
	return ""
}

// fetchAccount reads one extra account's usage.
func fetchAccount(a usageAccount, id, name string) usageProvider {
	p := usageProvider{ID: id, Kind: a.Kind, Name: name, Plan: accountPlan(a.Kind)}
	switch a.Kind {
	case "opencode":
		return fetchOpenCodeUsage(p, a.Key)
	case "ollama":
		return fetchOllamaUsage(p, a.Key)
	case "vercel":
		return fetchVercelUsage(p, a.Key)
	case "openkodo":
		return fetchOpenKodoUsage(p, a.Key)
	case "deepseek":
		return fetchDeepSeekUsage(p, a.Key)
	case "commandcode":
		return fetchCommandCodeUsage(p, a.Key)
	case "custom":
		return fetchCustomUsage(p, a.Key, a.URL)
	}
	p.Err = "unknown account kind"
	return p
}

// fetchCustomUsage reads a custom endpoint's usage.
func fetchCustomUsage(p usageProvider, key, url string) usageProvider {
	p.At = time.Now()
	if url == "" {
		p.Err = "no endpoint"
		return p
	}
	var resp struct {
		Plan    string `json:"plan"`
		Windows []struct {
			Label    string  `json:"label"`
			Used     float64 `json:"used"`
			StartsAt string  `json:"starts_at"`
			ResetsAt string  `json:"resets_at"`
		} `json:"windows"`
	}
	if err := getUsageJSON(url, key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	p.Plan = resp.Plan
	for _, w := range resp.Windows {
		p.Windows = append(p.Windows, usageWindow{
			Label:    w.Label,
			Used:     nonNegative(w.Used),
			StartsAt: parseUsageTime(w.StartsAt),
			ResetsAt: parseUsageTime(w.ResetsAt),
		})
	}
	if len(p.Windows) == 0 {
		p.Err = "no usage windows"
	}
	return p
}

// usageChoice is one plan the settings picker can pin: the four auto-read
// ones, then every account added in Settings.
type usageChoice struct {
	ID    string
	Label string
}

func (w *workspace) usageChoices() []usageChoice {
	// The accounts added under 供应商, which is what the picker sits under.
	var out []usageChoice
	for i, a := range w.settings.UsageAccounts {
		out = append(out, usageChoice{accountID(a, i), accountName(a, i)})
	}
	return out
}

var deepSeekBalanceURL = "https://api.deepseek.com/user/balance"

// DeepSeek
//
// DeepSeek sells credit rather than a rolling quota, so the balance endpoint
// is the whole picture: what is left, in its own currency.
func fetchDeepSeekUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp struct {
		Available bool `json:"is_available"`
		Infos     []struct {
			Currency string `json:"currency"`
			Total    string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if err := getUsageJSON(deepSeekBalanceURL, key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	if len(resp.Infos) == 0 {
		p.Err = "no balance"
		return p
	}
	symbol := "$"
	if resp.Infos[0].Currency == "CNY" {
		symbol = "¥"
	}
	p.Balance = symbol + resp.Infos[0].Total
	return p
}

// Command Code
//
// Its CLI reads four endpoints under api.commandcode.ai: whoami for the org,
// billing/credits for the plan's credits and the 5-hour and weekly windows,
// billing/subscriptions for the billing period, and usage/summary for the
// spend inside it.
var commandCodeBase = "https://api.commandcode.ai"

func fetchCommandCodeUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var who struct {
		Org struct {
			ID string `json:"id"`
		} `json:"org"`
	}
	if err := getUsageJSON(commandCodeBase+"/alpha/whoami?limits=1", key, &who); err != nil {
		p.Err = err.Error()
		return p
	}
	org := url.QueryEscape(who.Org.ID)

	type commandWindow struct {
		Used    float64 `json:"used"`
		Cap     float64 `json:"cap"`
		ResetAt string  `json:"resetAt"`
	}
	var credits struct {
		Credits struct {
			Monthly   float64 `json:"monthlyCredits"`
			Purchased float64 `json:"purchasedCredits"`
			Free      float64 `json:"freeCredits"`
			Windows   *struct {
				FiveHour *commandWindow `json:"fiveHour"`
				Weekly   *commandWindow `json:"weekly"`
			} `json:"windowLimits"`
		} `json:"credits"`
	}
	if err := getUsageJSON(commandCodeBase+"/alpha/billing/credits?orgId="+org, key, &credits); err != nil {
		p.Err = err.Error()
		return p
	}
	var sub struct {
		Data struct {
			PlanID      string `json:"planId"`
			Status      string `json:"status"`
			PeriodStart string `json:"currentPeriodStart"`
			PeriodEnd   string `json:"currentPeriodEnd"`
		} `json:"data"`
	}
	_ = getUsageJSON(commandCodeBase+"/alpha/billing/subscriptions?orgId="+org, key, &sub)
	var summary struct {
		TotalCost float64 `json:"totalCost"`
	}
	since := ""
	if sub.Data.PeriodStart != "" {
		since = "&since=" + url.QueryEscape(sub.Data.PeriodStart)
	}
	_ = getUsageJSON(commandCodeBase+"/alpha/usage/summary?orgId="+org+since, key, &summary)

	p.Plan = commandPlanName(sub.Data.PlanID)
	addWindow := func(label string, used, cap float64, resets time.Time, span time.Duration) {
		if cap <= 0 {
			return
		}
		if used < 0 {
			used = 0
		}
		w := usageWindow{Label: label, Used: nonNegative(used / cap * 100), ResetsAt: resets}
		if !resets.IsZero() && span > 0 {
			w.StartsAt = resets.Add(-span)
		}
		p.Windows = append(p.Windows, w)
	}
	if windows := credits.Credits.Windows; windows != nil {
		if w := windows.FiveHour; w != nil {
			addWindow("5h", w.Used, w.Cap, parseUsageTime(w.ResetAt), 5*time.Hour)
		}
		if w := windows.Weekly; w != nil {
			addWindow("7d", w.Used, w.Cap, parseUsageTime(w.ResetAt), 7*24*time.Hour)
		}
	}
	pool := credits.Credits.Monthly + credits.Credits.Purchased + credits.Credits.Free
	if pool > 0 {
		used := summary.TotalCost
		if used > pool {
			used = pool
		}
		w := usageWindow{
			Label:    "Month",
			Used:     nonNegative(used / pool * 100),
			StartsAt: parseUsageTime(sub.Data.PeriodStart),
			ResetsAt: parseUsageTime(sub.Data.PeriodEnd),
		}
		p.Windows = append(p.Windows, w)
	}
	if len(p.Windows) == 0 && p.Balance == "" {
		p.Err = "no usage"
	}
	return p
}

// commandPlanName turns a plan id into the name its docs use: individual-goat
// is GOAT, individual-max is Max.
func commandPlanName(id string) string {
	name := strings.TrimPrefix(strings.ToLower(id), "individual-")
	name = strings.TrimPrefix(name, "teams-")
	name = strings.TrimSuffix(name, "-v1")
	switch name {
	case "go":
		return "Go"
	case "goat":
		return "GOAT"
	case "pro":
		return "Pro"
	case "max":
		return "Max"
	case "ultra":
		return "Ultra"
	case "provider":
		return "Provider"
	}
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + name[1:]
}
