#!/usr/bin/env python3
"""把 Gexi 侧栏里丢失的会话接回 workspace.json。

会话文件一直在 ~/.pi/agent/sessions/... 里，丢的只是 workspace.json
里指向它们的条目。每个接回的会话都是一条 dormant 布局：不启动进程，
只有在侧栏选中它时才 resume 同一个 pi 会话。
"""
import json, os, re, sys, glob, uuid, datetime, shutil

GEXI_HOME = os.path.expanduser("~/Library/Application Support/Gexi")
WS = os.path.join(GEXI_HOME, "workspace.json")
PROJ_DIR = "/Users/gepeng/Documents/coolweb/Gexi"
SESS_DIR = os.path.expanduser("~/.pi/agent/sessions/--Users-gepeng-Documents-coolweb-Gexi--")
SWEET = "/Users/gepeng/.local/share/sweet/current/bin/sweet"
UUID_NS = uuid.UUID("6f1d9b0e-0000-4000-8000-000000000000")
PAT = re.compile("--session[^0-9a-f]*([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})")
MIN_MSGS = 12

def referenced_ids(state):
    """workspace 里已经引用到的 pi 会话 id。"""
    found = set()
    def walk(node):
        if isinstance(node, dict):
            for k, v in node.items():
                if k == "command" and isinstance(v, list):
                    found.update(PAT.findall(" ".join(map(str, v))))
                else:
                    walk(v)
        elif isinstance(node, list):
            for v in node: walk(v)
    for key in ("projects", "idleSessions", "archivedSessions"):
        walk(state.get(key))
    return found

def read_session(path):
    sid = ""; n = 0; first = ""
    for line in open(path, encoding="utf-8", errors="replace"):
        line = line.strip()
        if not line: continue
        try: o = json.loads(line)
        except Exception: continue
        n += 1
        if o.get("type") == "session": sid = o.get("id") or sid
        if not first and o.get("type") == "message":
            m = o.get("message") or {}
            c = m.get("content"); t = ""
            if isinstance(c, str): t = c
            elif isinstance(c, list):
                for b in c:
                    if isinstance(b, dict) and b.get("type") == "text":
                        t = b.get("text", ""); break
            if m.get("role") == "user" and t.strip(): first = t.strip()
    return sid, n, first

def label_for(mtime, first):
    day = datetime.datetime.fromtimestamp(mtime).strftime("%Y%m%d")
    text = re.sub(r"\s+", " ", first).strip()
    kind = "需求"
    if any(w in text for w in ("查一下", "为什么", "为啥", "怎么", "报错")): kind = "问题"
    if any(w in text for w in ("测试", "对比", "基准")): kind = "测试"
    text = text[:28]
    return "%s|%s|%s" % (day, kind, text) if text else day

def main():
    apply = "--apply" in sys.argv
    # 默认只接回今天丢的：更早的会话属于另一批，是否也要回来由用户决定。
    only_today = "--all" not in sys.argv
    today = datetime.date.today().strftime("%Y-%m-%d")
    state = json.load(open(WS))
    known = referenced_ids(state)
    lost = []
    for f in glob.glob(os.path.join(SESS_DIR, "*.jsonl")):
        sid, n, first = read_session(f)
        if not sid or sid in known or n < MIN_MSGS:
            continue
        mtime = os.stat(f).st_mtime
        if only_today and datetime.date.fromtimestamp(mtime).strftime("%Y-%m-%d") != today:
            continue
        lost.append((mtime, sid, n, first))
    lost.sort(key=lambda r: r[0])  # 旧的在前面
    if not lost:
        print("没有需要接回的会话。")
        return

    pr = None
    for p in state.get("projects") or []:
        if (p.get("dir") or "").rstrip("/") == PROJ_DIR:
            pr = p; break
    if pr is None:
        pr = {"id": str(uuid.uuid4()), "dir": PROJ_DIR, "sessions": []}
        state.setdefault("projects", []).append(pr)
    sessions = pr.setdefault("sessions", [])

    print("接回 %d 个会话到 %s：\n" % (len(lost), PROJ_DIR))
    for mtime, sid, n, first in lost:
        label = label_for(mtime, first)
        when = datetime.datetime.fromtimestamp(mtime).strftime("%m-%d %H:%M")
        print("  %s  %-4d  %s" % (when, n, label))
        sessions.append({
            "id": str(uuid.uuid5(UUID_NS, sid)),
            "root": {
                "type": "leaf",
                "pane": {
                    "id": str(uuid.uuid5(UUID_NS, "pane:" + sid)),
                    "command": ["/bin/zsh", "-lc",
                                "'%s' --session '%s'" % (SWEET, sid)],
                    "workingDirectory": PROJ_DIR,
                    "label": label,
                    "agent": True,
                },
            },
        })

    if not apply:
        print("\n[dry-run] 没有写入。确认后加 --apply。")
        return
    shutil.copy2(WS, WS + ".before-recover-" + datetime.datetime.now().strftime("%Y%m%d-%H%M%S"))
    tmp = WS + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(state, fh, ensure_ascii=False, indent=2)
    os.replace(tmp, WS)
    print("\n已写入 %s，Gexi 项目现在有 %d 个会话。" % (WS, len(sessions)))

if __name__ == "__main__":
    main()