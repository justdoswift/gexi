package main

import (
	"errors"

	"github.com/justdoswift/gexi/locales"
)

// ensureSweetAutoInstall starts one background install of Sweet when the
// launcher Gexi would use is missing. Calls share the in-flight attempt; a
// failed attempt is remembered unless retry is true, so pane redraws do not
// hammer the network. The returned channel is closed when the attempt ends.
func (w *workspace) ensureSweetAutoInstall(retry bool) <-chan struct{} {
	if w == nil || sweetExecutable() != "sweet" {
		return nil
	}
	w.sweetAutoMu.Lock()
	defer w.sweetAutoMu.Unlock()
	if w.sweetAutoDone != nil {
		return w.sweetAutoDone
	}
	if w.sweetAutoTried && w.sweetAutoErr != nil && !retry {
		return nil
	}
	w.sweetAutoTried = true
	w.sweetAutoErr = nil
	done := make(chan struct{})
	w.sweetAutoDone = done
	go func() {
		before := sweetInstalledVersion()
		installed, latest, updated, err := installLatestSweet(before, nil)
		finish := func() {
			if installed != "" {
				w.sweetInstalled = installed
			}
			if latest != "" {
				w.sweetLatest = latest
			}
			if err != nil {
				w.sweetActionErr = locales.SettingsSweetInstallFailed(err.Error())
			} else if updated {
				w.sweetActionErr = ""
				w.sweetNotice = locales.SettingsSweetNoticeInstalled(installed)
			}
			w.invalidateSettings()
			w.invalidate()
		}
		if w.win != nil {
			w.onMain(finish)
		} else {
			finish()
		}
		w.sweetAutoMu.Lock()
		w.sweetAutoErr = err
		close(done)
		w.sweetAutoDone = nil
		w.sweetAutoMu.Unlock()
	}()
	return done
}

// waitSweetInstalled installs Sweet when missing and waits for that attempt.
// It is called off the main thread (Sweet App startup) and retries a previous
// automatic failure because the user explicitly asked to start or retry.
func (w *workspace) waitSweetInstalled() error {
	if w == nil {
		if sweetExecutable() == "sweet" {
			return errors.New("Sweet is not installed")
		}
		return nil
	}
	if sweetExecutable() != "sweet" {
		return nil
	}
	w.sweetAutoMu.Lock()
	if w.sweetAutoErr != nil && w.sweetAutoDone == nil {
		w.sweetAutoTried = false
		w.sweetAutoErr = nil
	}
	w.sweetAutoMu.Unlock()
	if done := w.ensureSweetAutoInstall(false); done != nil {
		<-done
	}
	w.sweetAutoMu.Lock()
	err := w.sweetAutoErr
	w.sweetAutoMu.Unlock()
	if err != nil {
		return err
	}
	if sweetExecutable() == "sweet" {
		return errors.New("Sweet is not installed")
	}
	return nil
}

// sweetAutoInstallStatus reports whether an automatic install is running and
// the last attempt's error, if it failed.
func (w *workspace) sweetAutoInstallStatus() (bool, error) {
	if w == nil {
		return false, nil
	}
	w.sweetAutoMu.Lock()
	defer w.sweetAutoMu.Unlock()
	return w.sweetAutoDone != nil, w.sweetAutoErr
}
