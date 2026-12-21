package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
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

// moneyLeft is what is left of the window's dollar allowance.
func (w usageWindow) moneyLeft() float64 {
	left := w.LimitUSD - w.UsedUSD
	if left < 0 {
		return 0
	}
	return left
}

// hasMoney is whether the window can be read in dollars at all. A plan that
// only reports a percentage has no allowance to subtract from.
func (w usageWindow) hasMoney() bool {
	return w.HasMoney && w.LimitUSD > 0
}

// formatMoney is a dollar amount as the notch writes it: cents, so $12.40
// left does not read as $12.
func formatMoney(v float64) string {
	return fmt.Sprintf("$%.2f", v)
}

// leftValue is the window's remainder in the unit the notch is set to: the
// share still unspent, or what is left of the dollar allowance. A window
// without a dollar allowance keeps its share, so a percent-only plan still
// reads when the notch is in dollars.
func (w usageWindow) leftValue(money bool) string {
	if money && w.hasMoney() {
		return formatMoney(w.moneyLeft())
	}
	return formatPercent(w.remaining())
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
	elapsed, ok := w.elapsedShare()
	if !ok {
		return 0, false
	}
	return 100*elapsed - w.Used, true
}

// elapsedShare is how much of the window's time has run, from 0 to 1: the
// point on the bar where an even burn would have this much used. A window
// whose start is unknown has no such point, so it reports false and the bar
// draws no mark.
func (w usageWindow) elapsedShare() (float64, bool) {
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
	return elapsed, true
}

// shownPace is the window's pace at the precision it is written in: a tenth
// of a percent, the last digit the band and the menu both show. A pace that
// rounds to zero is level with the even burn; anything the number still shows
// keeps its sign, so a plan half a percent over reads as over rather than as
// level just because the gap is small.
func (w usageWindow) shownPace() (value float64, ok bool) {
	v, ok := w.pace()
	if !ok {
		return 0, false
	}
	return math.Round(v*10) / 10, true
}

// paceText is the window's room to spare or its overage against an even burn,
// as a percentage of the limit, or as dollars of a dollar allowance, or that
// it is on pace. Empty when the window has no start and so no pace.
func paceText(w usageWindow, money bool) string {
	value, ok := w.shownPace()
	if !ok {
		return ""
	}
	if value == 0 {
		return locales.IslandOnPace()
	}
	over := value < 0
	text, _ := paceValue(w, money)
	if over {
		return locales.IslandOverPace(text)
	}
	return locales.IslandRemaining(text)
}

// leftText is the share of the window still unspent, or what is left of its
// dollar allowance.
func leftText(w usageWindow, money bool) string {
	return locales.IslandLeft(w.leftValue(money))
}

// paceWord is the window's pace in a word and a number, for the panel row:
// "ahead 16%" reads against the bar's mark, where a bare 16% next to
// "59% left" read as a second remainder. Empty when the window has no start,
// and "level" when the gap rounds away.
func paceWord(w usageWindow, money bool) string {
	value, ok := w.shownPace()
	if !ok {
		return ""
	}
	if value == 0 {
		return locales.IslandOnPace()
	}
	over := value < 0
	text, _ := paceValue(w, money)
	if over {
		return locales.IslandOverPace(text)
	}
	return locales.IslandAhead(text)
}

// paceValue is the window's pace as a bare amount, without the word that
// says whether it is spare or over: the resting band colours it instead. It
// reads at the same precision as the band's own, so a plan's headroom is the
// same number on both surfaces. A dollar window's pace is the same share of
// its allowance, in dollars.
func paceValue(w usageWindow, money bool) (string, bool) {
	value, ok := w.shownPace()
	if !ok {
		return "", false
	}
	if value < 0 {
		value = -value
	}
	if money && w.hasMoney() {
		return formatMoney(value / 100 * w.LimitUSD), true
	}
	return formatPercent(value), true
}

// shownProviders leaves out the plans with nothing to show: one that is not
// signed in, or whose read failed before it had any numbers, would only take
// a row for an error. A plan with numbers keeps them through a failed read.
func shownProviders(in []usageProvider) []usageProvider {
	out := in[:0:0]
	for _, p := range in {
		// A plan that could not be read keeps its row: vanishing from the
		// panel says less than standing there with what it last knew.
		if len(p.Windows) > 0 || p.Balance != "" || p.Err != "" {
			out = append(out, p)
		}
	}
	return out
}

// usageStore fetches the providers off the UI thread and keeps the last
// snapshot for the island to draw.
type usageStore struct {
	mu        sync.Mutex
	providers []usageProvider
	at        time.Time
	loading   bool
	changed   func()
	// accounts reads the extra accounts from the settings, so one added in
	// Settings is picked up on the next refresh.
	accounts func() []usageAccount
}

func (s *usageStore) snapshot() ([]usageProvider, time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]usageProvider, len(s.providers))
	copy(out, s.providers)
	return out, s.at, s.loading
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
		// A read that failed keeps the numbers it last had: a provider that
		// rate-limits or drops a request must not vanish from the panel, and
		// the band must not fall to another plan because a read errored.
		for i, p := range providers {
			if p.Err == "" {
				continue
			}
			if before, ok := providerByID(s.providers, p.ID); ok && (len(before.Windows) > 0 || before.Balance != "") {
				p.Windows, p.Balance, p.Plan = before.Windows, before.Balance, before.Plan
				providers[i] = p
			}
		}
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

// providerByID finds the same account in an earlier read.
func providerByID(ps []usageProvider, id string) (usageProvider, bool) {
	for _, p := range ps {
		if p.ID == id {
			return p, true
		}
	}
	return usageProvider{}, false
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

// vercelTokenPassUSD is the fallback monthly Token Pass allowance when the
// credits response does not state one.
const vercelTokenPassUSD = 150

type vercelTokenPass struct {
	Granted   string `json:"granted"`
	Remaining string `json:"remaining"`
	ResetsAt  string `json:"resets_at"`
}

type vercelCreditsResponse struct {
	Balance   string           `json:"balance"`
	TotalUsed string           `json:"total_used"`
	TokenPass *vercelTokenPass `json:"token_pass"`
}

// vercelTokenPassWindow builds the Token Pass window from the credits API.
// The granted amount is what the plan actually allows ($5, $150, ...), so
// the percentage and overage must use it rather than a fixed allowance.
func vercelTokenPassWindow(tp *vercelTokenPass) (usageWindow, bool) {
	if tp == nil {
		return usageWindow{}, false
	}
	remaining, err := strconv.ParseFloat(tp.Remaining, 64)
	if err != nil || remaining < 0 {
		return usageWindow{}, false
	}
	limit := float64(vercelTokenPassUSD)
	if granted, err := strconv.ParseFloat(tp.Granted, 64); err == nil && granted > 0 {
		limit = granted
	}
	used := nonNegative(limit - remaining)
	w := usageWindow{
		Label:    "Token Pass",
		Used:     nonNegative(used / limit * 100),
		HasMoney: true,
		UsedUSD:  used,
		LimitUSD: limit,
		ResetsAt: parseUsageTime(tp.ResetsAt),
	}
	if !w.ResetsAt.IsZero() {
		w.StartsAt = w.ResetsAt.AddDate(0, -1, 0)
	}
	return w, true
}

func fetchVercelUsage(p usageProvider, key string) usageProvider {
	p.At = time.Now()
	var resp vercelCreditsResponse
	if err := getUsageJSON("https://ai-gateway.vercel.sh/v1/credits", key, &resp); err != nil {
		p.Err = err.Error()
		return p
	}
	if w, ok := vercelTokenPassWindow(resp.TokenPass); ok {
		p.Windows = append(p.Windows, w)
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
