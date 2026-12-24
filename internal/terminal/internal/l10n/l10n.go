// Package l10n holds the handful of strings the terminal plugin shows.
package l10n

import "strings"

type Messages struct{ locale string }

func In(locale string) Messages { return Messages{locale: strings.ToLower(locale)} }

func (m Messages) pick(en, zhHans, zhHant string) string {
	switch {
	case strings.HasPrefix(m.locale, "zh-hant"), strings.HasPrefix(m.locale, "zh-tw"), strings.HasPrefix(m.locale, "zh-hk"):
		return zhHant
	case strings.HasPrefix(m.locale, "zh"):
		return zhHans
	}
	return en
}

func (m Messages) Copy() string               { return m.pick("Copy", "复制", "複製") }
func (m Messages) Paste() string              { return m.pick("Paste", "粘贴", "貼上") }
func (m Messages) SelectAll() string          { return m.pick("Select All", "全选", "全選") }
func (m Messages) ClearTerminal() string      { return m.pick("Clear", "清除", "清除") }
func (m Messages) ClipboardRead() string      { return m.pick("A program wants to read the clipboard", "某程序想要读取剪贴板", "某個程式想要讀取剪貼簿") }
func (m Messages) ClipboardReadAllow() string { return m.pick("Allow", "允许", "允許") }
func (m Messages) ClipboardReadDeny() string  { return m.pick("Deny", "拒绝", "拒絕") }
func (m Messages) ClipboardReadEmpty() string { return m.pick("The clipboard is empty.", "剪贴板中没有文本。", "剪貼簿中沒有文字。") }
