(() => {
  const root = document.documentElement;
  const reduce = window.matchMedia('(prefers-reduced-motion: reduce)');

  /* ---------- theme ---------- */

  const themeKey = 'gexi-theme';
  const toggle = document.getElementById('theme-toggle');
  const systemDark = window.matchMedia('(prefers-color-scheme: dark)');
  const themeColor = document.querySelector('meta[name="theme-color"]');

  const storedTheme = () => {
    try {
      return localStorage.getItem(themeKey);
    } catch {
      return null;
    }
  };

  const applyTheme = (theme) => {
    root.dataset.theme = theme;
    if (toggle) {
      const next = theme === 'dark' ? 'light' : 'dark';
      toggle.setAttribute('aria-label', next === 'dark' ? toggle.dataset.labelDark : toggle.dataset.labelLight);
    }
    if (themeColor) {
      const bg = getComputedStyle(root).getPropertyValue('--tone-bg').trim();
      if (bg) themeColor.setAttribute('content', bg);
    }
  };

  applyTheme(storedTheme() || (systemDark.matches ? 'dark' : 'light'));

  if (toggle) {
    toggle.addEventListener('click', () => {
      const next = root.dataset.theme === 'dark' ? 'light' : 'dark';
      try {
        localStorage.setItem(themeKey, next);
      } catch {
        /* private mode: the toggle still works for this page */
      }
      applyTheme(next);
    });
  }

  const onSystemTheme = (event) => {
    if (!storedTheme()) applyTheme(event.matches ? 'dark' : 'light');
  };
  if (systemDark.addEventListener) systemDark.addEventListener('change', onSystemTheme);
  else if (systemDark.addListener) systemDark.addListener(onSystemTheme);

  /* ---------- copy buttons ---------- */

  document.querySelectorAll('[data-copy]').forEach((button) => {
    button.addEventListener('click', async () => {
      const row = button.closest('.cmd-row') || button.parentElement;
      const code = row ? row.querySelector('code') : null;
      if (!code) return;
      const clone = code.cloneNode(true);
      clone.querySelectorAll('.prompt').forEach((el) => el.remove());
      const text = clone.textContent.trim();
      try {
        await navigator.clipboard.writeText(text);
        button.dataset.copied = 'true';
        window.setTimeout(() => {
          delete button.dataset.copied;
        }, 1600);
      } catch {
        const range = document.createRange();
        range.selectNodeContents(code);
        const selection = window.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
      }
    });
  });

  /* ---------- the live window: split, close, focus ---------- */

  document.querySelectorAll('[data-panes-app]').forEach((app) => {
    const panes = app.querySelector('[data-panes]');
    if (!panes) return;
    const status = app.querySelector('[data-pane-status]');
    const template = document.getElementById('pane-template');

    const sync = () => {
      const count = panes.querySelectorAll(':scope > .pane').length;
      panes.dataset.count = String(count);
      if (status) {
        const pattern = count === 1 ? panes.dataset.one || '{n}' : panes.dataset.many || '{n}';
        status.textContent = pattern.replace('{n}', String(count));
      }
      const full = count >= 4;
      panes.querySelectorAll('[data-act="split"]').forEach((button) => {
        button.disabled = full;
        button.setAttribute('aria-disabled', String(full));
      });
    };

    const focusPane = (pane) => {
      panes.querySelectorAll(':scope > .pane').forEach((item) => {
        item.classList.toggle('focused', item === pane);
      });
    };

    panes.addEventListener('click', (event) => {
      const button = event.target.closest('[data-act]');
      const pane = event.target.closest('.pane');
      if (!pane) return;

      if (!button) {
        focusPane(pane);
        return;
      }

      const act = button.dataset.act;
      if (act === 'split') {
        if (panes.querySelectorAll(':scope > .pane').length >= 4 || !template) return;
        const next = template.content.firstElementChild.cloneNode(true);
        panes.appendChild(next);
        focusPane(next);
        sync();
        if (!reduce.matches) {
          next.animate(
            [
              { opacity: 0, transform: 'translateY(4px)' },
              { opacity: 1, transform: 'none' },
            ],
            { duration: 160, easing: 'cubic-bezier(0.2, 0.8, 0.2, 1)' }
          );
        }
        button.blur();
      } else if (act === 'close') {
        const all = panes.querySelectorAll(':scope > .pane');
        if (all.length <= 1) return;
        const wasFocused = pane.classList.contains('focused');
        pane.remove();
        if (wasFocused) focusPane(panes.querySelector(':scope > .pane'));
        sync();
      }
    });

    sync();
  });

  /* ---------- session rows ---------- */

  document.querySelectorAll('.win-side').forEach((side) => {
    side.addEventListener('click', (event) => {
      const row = event.target.closest('.sess');
      if (!row) return;
      side.querySelectorAll('.sess').forEach((item) => item.classList.toggle('active', item === row));
    });
  });

  document.querySelectorAll('.session-stack').forEach((stack) => {
    stack.addEventListener('click', (event) => {
      const row = event.target.closest('.stack-row');
      if (!row) return;
      stack.querySelectorAll('.stack-row').forEach((item) => {
        item.dataset.on = String(item === row);
      });
    });
  });

  /* ---------- CLI: the sticky terminal follows the step in view ---------- */

  const cliSteps = Array.from(document.querySelectorAll('.cli-step[data-step]'));
  const termLines = Array.from(document.querySelectorAll('.term-line[data-step]'));

  if (cliSteps.length) {
    const paint = (active) => {
      cliSteps.forEach((step) => {
        step.dataset.active = String(Number(step.dataset.step) === active);
      });
      termLines.forEach((line) => {
        line.dataset.on = String(Number(line.dataset.step) <= active);
      });
    };

    let activeStep = 1;
    paint(activeStep);

    if ('IntersectionObserver' in window) {
      const observer = new IntersectionObserver(
        (entries) => {
          entries.forEach((entry) => {
            if (!entry.isIntersecting) return;
            const step = Number(entry.target.dataset.step);
            if (!step || step === activeStep) return;
            activeStep = step;
            paint(activeStep);
          });
        },
        { rootMargin: '-40% 0px -45% 0px', threshold: 0 }
      );
      cliSteps.forEach((step) => observer.observe(step));
    }
  }

  /* ---------- worktree track ---------- */

  const stops = Array.from(document.querySelectorAll('.stop'));
  if (stops.length) {
    if ('IntersectionObserver' in window && !reduce.matches) {
      const observer = new IntersectionObserver(
        (entries) => {
          entries.forEach((entry) => {
            if (!entry.isIntersecting) return;
            entry.target.dataset.on = 'done';
            observer.unobserve(entry.target);
          });
        },
        { threshold: 0.35 }
      );
      stops.forEach((stop) => observer.observe(stop));
    } else {
      stops.forEach((stop) => {
        stop.dataset.on = 'done';
      });
    }
  }
})();
