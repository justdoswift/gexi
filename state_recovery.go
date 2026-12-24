package main

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// sweetAppHistoryExists reports whether the pane has a persisted Sweet App
// chat. Old layouts could lose the sweetApp flag and save a login shell
// command instead; the history file is the durable record that it was a
// Sweet App pane.
func sweetAppHistoryExists(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" || !sweetPaneFileSafe(id) {
		return false
	}
	info, err := os.Stat(sweetChatPath(id))
	return err == nil && !info.IsDir() && info.Size() > 0
}

// savedPiSessionPath returns the --session file of a saved Pi pane command.
func savedPiSessionPath(command []string) string {
	raw, ok := rawCommand(command)
	if !ok || agentCommandName(raw) != "pi" {
		return ""
	}
	fields := strings.Fields(raw)
	for i := 0; i < len(fields); i++ {
		if fields[i] == "--session" && i+1 < len(fields) {
			return strings.Trim(fields[i+1], "'\"")
		}
		if strings.HasPrefix(fields[i], "--session=") {
			return strings.Trim(strings.TrimPrefix(fields[i], "--session="), "'\"")
		}
	}
	return ""
}

// sweetSessionForSavedPi detects a Sweet CLI conversation saved as a plain
// Pi resume command. Pi and Sweet share Pi session files, but only Sweet
// writes the sweet_* system prompt sections; recovering the Sweet command
// keeps the next launch in Sweet instead of plain pi.
func sweetSessionForSavedPi(command []string) (string, bool) {
	path := savedPiSessionPath(command)
	if path == "" {
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 32*1024*1024)
	sessionID := ""
	for scanner.Scan() {
		var rec struct {
			Type    string `json:"type"`
			ID      string `json:"id"`
			Message struct {
				Role     string                     `json:"role"`
				Sections map[string]json.RawMessage `json:"sections"`
			} `json:"message"`
		}
		if json.Unmarshal(scanner.Bytes(), &rec) != nil {
			continue
		}
		if rec.Type == "session" && rec.ID != "" {
			sessionID = rec.ID
		}
		if rec.Type == "message" && rec.Message.Role == "system" {
			for key := range rec.Message.Sections {
				if strings.HasPrefix(key, "sweet_") {
					if sessionID == "" {
						base := strings.TrimSuffix(filepath.Base(path), ".jsonl")
						if i := strings.LastIndex(base, "_"); i >= 0 && i+1 < len(base) {
							sessionID = base[i+1:]
						}
					}
					return sessionID, sessionID != ""
				}
			}
			return "", false
		}
	}
	return "", false
}
