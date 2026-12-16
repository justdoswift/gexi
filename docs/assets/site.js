(() => {
  const zh = (document.documentElement.lang || '').toLowerCase().indexOf('zh') === 0;
  const t = (en, cn) => (zh ? cn : en);
  const reduce = window.matchMedia('(prefers-reduced-motion: reduce)').matches;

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
        window.setTimeout(() => { delete button.dataset.copied; }, 1600);
      } catch {
        const range = document.createRange();
        range.selectNodeContents(code);
        const selection = window.getSelection();
        selection.removeAllRanges();
        selection.addRange(range);
      }
    });
  });

  /* ---------- hero window: split, close, focus, themes ---------- */

  function setupWindow(app) {
    const panes = app.querySelector('[data-panes]');
    const status = app.querySelector('[data-pane-status]');
    const template = document.getElementById('pane-template');
    if (!panes) return;

    const sync = () => {
      const count = panes.querySelectorAll(':scope > .pane').length;
      panes.dataset.count = String(count);
      if (status) status.textContent = t(count + (count === 1 ? ' pane' : ' panes'), count + ' 个窗格');
      const full = count >= 4;
      panes.querySelectorAll('[data-act="split"]').forEach((b) => {
        b.disabled = full;
        b.setAttribute('aria-disabled', String(full));
      });
    };

    const focusPane = (pane) => {
      panes.querySelectorAll(':scope > .pane').forEach((p) => p.classList.toggle('focused', p === pane));
    };

    panes.addEventListener('click', (event) => {
      const button = event.target.closest('.pane-btn');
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
        if (!reduce && next.animate) {
          next.animate(
            [{ transform: 'scale(.985)' }, { transform: 'none' }],
            { duration: 220, easing: 'cubic-bezier(.2,.8,.2,1)' }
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
  }

  const heroWindow = document.querySelector('.window[data-ui]');
  if (heroWindow) {
    setupWindow(heroWindow);

    const picks = Array.from(document.querySelectorAll('[data-theme-pick]'));
    const currentTheme = document.querySelector('[data-theme-current]');
    picks.forEach((pick) => {
      pick.addEventListener('click', () => {
        const theme = pick.dataset.themePick;
        heroWindow.dataset.theme = theme;
        picks.forEach((p) => p.setAttribute('aria-pressed', String(p === pick)));
        if (currentTheme) currentTheme.textContent = pick.title || pick.textContent.trim();
      });
    });

    const side = heroWindow.querySelector('.win-side');
    if (side) {
      side.addEventListener('click', (event) => {
        const row = event.target.closest('.sess');
        if (!row) return;
        side.querySelectorAll('.sess').forEach((s) => s.classList.toggle('active', s === row));
      });
    }
  }

  /* ---------- session panel rows ---------- */

  const sessionPanel = document.querySelector('[data-session-panel]');
  if (sessionPanel) {
    sessionPanel.addEventListener('click', (event) => {
      const row = event.target.closest('.srow');
      if (row) {
        sessionPanel.querySelectorAll('.srow').forEach((r) => r.dataset.on = String(r === row));
        return;
      }
      const action = event.target.closest('[data-dialog-action]');
      if (!action) return;
      const result = sessionPanel.querySelector('[data-dialog-result]');
      if (!result) return;
      const keep = action.dataset.dialogAction === 'keep';
      result.textContent = keep
        ? t('Moved to the background; restore it in Settings › Worktrees.', '已移到后台；可在设置 › 工作树里找回。')
        : t('Pane closed.', '窗格已关闭。');
      result.hidden = false;
    });
  }

  /* ---------- CLI tabs ---------- */

  const cliTabs = Array.from(document.querySelectorAll('[data-cli-tab]'));
  const cliPanels = Array.from(document.querySelectorAll('[data-cli-panel]'));
  if (cliTabs.length && cliPanels.length) {
    const activate = (id) => {
      cliTabs.forEach((tab) => {
        const on = tab.dataset.cliTab === id;
        tab.setAttribute('aria-selected', String(on));
        tab.tabIndex = on ? 0 : -1;
      });
      cliPanels.forEach((panel) => { panel.hidden = panel.dataset.cliPanel !== id; });
    };
    cliTabs.forEach((tab, i) => {
      tab.tabIndex = i === 0 ? 0 : -1;
      tab.addEventListener('click', () => activate(tab.dataset.cliTab));
      tab.addEventListener('keydown', (event) => {
        if (!['ArrowDown', 'ArrowUp', 'ArrowLeft', 'ArrowRight'].includes(event.key)) return;
        event.preventDefault();
        const dir = event.key === 'ArrowDown' || event.key === 'ArrowRight' ? 1 : -1;
        const next = cliTabs[(i + dir + cliTabs.length) % cliTabs.length];
        next.focus();
        activate(next.dataset.cliTab);
      });
    });
  }

  /* ---------- usage: h / w / m ---------- */

  const usageRow = document.querySelector('[data-usage-row]');
  if (usageRow) {
    const data = {
      h: {
        left: t('34% left', '剩余 34%'),
        pace: t('over 12%', '超量 12%'),
        cls: 'u-pace u-pace--over',
        fill: '66%',
        mark: '52%',
        reset: t('resets in 3h 10m', '3 小时 10 分后重置'),
      },
      w: {
        left: t('76% left', '剩余 76%'),
        pace: t('ahead 6%', '富余 6%'),
        cls: 'u-pace u-pace--ok',
        fill: '24%',
        mark: '30%',
        reset: t('resets in 4d 6h', '4 天 6 小时后重置'),
      },
      m: {
        left: t('62% left', '剩余 62%'),
        pace: t('ahead 8%', '富余 8%'),
        cls: 'u-pace u-pace--ok',
        fill: '38%',
        mark: '46%',
        reset: t('resets in 2h 14m', '2 小时 14 分后重置'),
      },
    };
    const left = usageRow.querySelector('[data-u-left]');
    const pace = usageRow.querySelector('[data-u-pace]');
    const fill = usageRow.querySelector('[data-u-fill]');
    const mark = usageRow.querySelector('[data-u-mark]');
    const bar = usageRow.querySelector('[data-u-bar]');
    const reset = usageRow.querySelector('[data-u-reset]');
    const buttons = Array.from(usageRow.querySelectorAll('[data-period]'));
    const activate = (period) => {
      const d = data[period];
      if (!d) return;
      buttons.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.period === period)));
      if (left) left.textContent = d.left;
      if (pace) { pace.textContent = d.pace; pace.className = d.cls; }
      if (fill) fill.style.width = d.fill;
      if (mark) mark.style.left = d.mark;
      if (bar) bar.classList.toggle('u-bar--over', d.cls.includes('over'));
      if (reset) reset.textContent = d.reset;
    };
    buttons.forEach((b) => b.addEventListener('click', () => activate(b.dataset.period)));
  }

  /* ---------- worktree scroll story ---------- */

  const wt = document.querySelector('[data-wt]');
  const wtCard = document.querySelector('[data-wt-card]');
  const wtSteps = Array.from(document.querySelectorAll('.wt-step'));
  const wtAction = document.querySelector('[data-wt-action]');
  const wtPath = document.querySelector('[data-wt-path]');
  const wtFill = document.querySelector('[data-wt-fill]');
  const wtLabels = zh
    ? ['WD', '+42 −17', 'PR #128', '合并', '已归档']
    : ['WD', '+42 −17', 'PR #128', 'Merge', 'Archived'];
  const wtTones = ['', '', 'violet', 'green', 'violet'];

  function setWtStep(i) {
    if (!wtCard) return;
    const step = Math.max(0, Math.min(4, i));
    wtCard.dataset.step = String(step);
    wtSteps.forEach((s, idx) => {
      if (idx === step) s.setAttribute('aria-current', 'step');
      else s.removeAttribute('aria-current');
    });
    if (wtAction) {
      wtAction.textContent = wtLabels[step];
      if (wtTones[step]) wtAction.dataset.tone = wtTones[step];
      else delete wtAction.dataset.tone;
    }
    if (wtPath) wtPath.textContent = step === 0 ? '~/aurora' : '~/Library/Application Support/Gexi/worktrees/aurora/feat-pricing';
    if (!reduce && wtCard && wtCard.animate) {
      const active = wtCard.querySelector('.wt-state[data-state="' + step + '"]');
      if (active) {
        active.animate(
          [{ opacity: 0, transform: 'translateY(4px)' }, { opacity: 1, transform: 'none' }],
          { duration: 180, easing: 'cubic-bezier(.2,.8,.2,1)' }
        );
      }
    }
  }

  /* ---------- motion ---------- */

  const gsap = window.gsap;
  const ScrollTrigger = window.ScrollTrigger;
  const animate = gsap && ScrollTrigger && !reduce;

  if (animate) {
    gsap.registerPlugin(ScrollTrigger);

    let lenis = null;
    if (window.Lenis) {
      lenis = new window.Lenis({ duration: 0.9, smoothWheel: true });
      lenis.on('scroll', ScrollTrigger.update);
      gsap.ticker.add((time) => { lenis.raf(time * 1000); });
      gsap.ticker.lagSmoothing(0);
    }

    document.querySelectorAll('a[href^="#"]').forEach((a) => {
      a.addEventListener('click', (event) => {
        const id = a.getAttribute('href').slice(1);
        const el = document.getElementById(id);
        if (!el) return;
        event.preventDefault();
        if (lenis) lenis.scrollTo(el, { offset: -80, duration: 1.05 });
        else el.scrollIntoView({ behavior: 'smooth', block: 'start' });
      });
    });

    /* hero entrance: transform only, so the headline is never clipped or hidden */
    gsap.from('.hero h1 .line > span', { yPercent: 16, duration: 1.05, ease: 'expo.out', stagger: 0.08 });
    gsap.from('.stage', { y: 26, duration: 0.9, ease: 'power3.out', delay: 0.12 });

    /* each chapter enters in the weight of its own material, transform only */
    const reveal = (selector, from, opts = {}) => {
      const targets = gsap.utils.toArray(selector);
      if (!targets.length) return;
      const trigger = opts.trigger ? (document.querySelector(opts.trigger) || targets[0]) : targets[0];
      gsap.from(targets, {
        ...from,
        duration: opts.duration || 0.7,
        ease: opts.ease || 'power3.out',
        stagger: opts.stagger || 0,
        clearProps: 'transform',
        scrollTrigger: { trigger, start: 'top 90%', once: true },
      });
    };
    gsap.utils.toArray('.chapter-head').forEach((el) => {
      gsap.from(el, { y: 14, duration: 0.65, ease: 'power3.out', clearProps: 'transform', scrollTrigger: { trigger: el, start: 'top 90%', once: true } });
    });
    /* sessions: the panel settles, then its notes count off in a row */
    reveal('.session-panel', { y: 18 }, { duration: 0.75 });
    reveal('.sessions-copy', { y: 14 });
    reveal('.notes .note', { y: 10 }, { duration: 0.55, stagger: 0.07, trigger: '.notes' });
    /* CLI: the window rises, the three commands follow like lines printed */
    reveal('.cli-window', { y: 16 }, { duration: 0.75 });
    reveal('.cli-tab', { y: 12 }, { duration: 0.55, stagger: 0.09, trigger: '.cli-tabs' });
    /* agents: the banner slides in from the notch side, rows settle under it */
    reveal('.notif', { x: 16 }, { duration: 0.65, ease: 'power2.out' });
    reveal('.state-row', { x: 10 }, { duration: 0.5, stagger: 0.07, trigger: '.states' });
    reveal('.table-wrap', { y: 14 });
    /* usage: the desk lands, bars fill from left to their real widths */
    reveal('.desk', { y: 16 }, { duration: 0.75 });
    gsap.fromTo('.u-bar i', { scaleX: 0 }, {
      scaleX: 1,
      transformOrigin: 'left center',
      duration: 0.9,
      stagger: 0.08,
      ease: 'power3.out',
      immediateRender: false,
      scrollTrigger: { trigger: '.desk', start: 'top 82%', once: true },
    });
    /* worktrees: the card rises, each step slides in along the rail */
    reveal('.wt-card', { y: 16 }, { duration: 0.75 });
    reveal('.wt-step', { y: 14 }, { duration: 0.55, stagger: 0.08, trigger: '.wt-steps' });
    /* install: the command card first, then requirements and questions */
    reveal('.cmd-card', { y: 14 }, { duration: 0.7 });
    reveal('.req', { y: 12 }, { duration: 0.6, stagger: 0.08, trigger: '.install-layout' });
    reveal('.faq-list details', { y: 10 }, { duration: 0.45, stagger: 0.05, trigger: '.faq-list' });

    /* worktree story: the pane header walks through the workflow with scroll */
    if (wt && wtSteps.length) {
      const stepsEl = document.querySelector('[data-wt-steps]') || wt;
      ScrollTrigger.create({
        trigger: stepsEl,
        start: 'top 72%',
        end: 'bottom 58%',
        onUpdate: (self) => {
          if (wtFill) wtFill.style.height = (self.progress * 100).toFixed(2) + '%';
        },
        onRefresh: (self) => {
          if (wtFill) wtFill.style.height = (self.progress * 100).toFixed(2) + '%';
        },
      });
      wtSteps.forEach((step, idx) => {
        ScrollTrigger.create({
          trigger: step,
          start: 'top 64%',
          end: 'bottom 36%',
          onToggle: (self) => { if (self.isActive) setWtStep(idx); },
          onEnter: () => setWtStep(idx),
          onEnterBack: () => setWtStep(idx),
        });
      });
    }

    /* nav marks the chapter in view */
    const links = Array.from(document.querySelectorAll('.nav-links a[href^="#"]'));
    const sections = links
      .map((a) => document.getElementById(a.getAttribute('href').slice(1)))
      .filter(Boolean);
    const setActive = (id) => {
      links.forEach((a) => {
        if (a.getAttribute('href') === '#' + id) a.setAttribute('aria-current', 'true');
        else a.removeAttribute('aria-current');
      });
    };
    sections.forEach((section) => {
      ScrollTrigger.create({
        trigger: section,
        start: 'top 45%',
        end: 'bottom 45%',
        onToggle: (self) => { if (self.isActive) setActive(section.id); },
        onEnter: () => setActive(section.id),
        onEnterBack: () => setActive(section.id),
      });
    });

    if (document.fonts && document.fonts.ready) {
      document.fonts.ready.then(() => ScrollTrigger.refresh());
    }
  } else if (wt) {
    setWtStep(0);
  }
})();
