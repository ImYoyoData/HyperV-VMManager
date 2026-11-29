#!/usr/bin/env python3
"""Generate one narration clip per scene and record exact durations."""
import json
import os
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent
TTS_SCRIPT = Path(r"C:\Users\12948\Desktop\tts-test\mmtts.py")
config = json.loads((ROOT / "narration.json").read_text(encoding="utf-8"))
out_dir = ROOT / "tts"
out_dir.mkdir(exist_ok=True)

results = []
existing = {}
durations_path = out_dir / "durations.json"
if durations_path.exists():
    try:
        for item in json.loads(durations_path.read_text(encoding="utf-8")):
            existing[item["id"]] = item
    except Exception:
        existing = {}

def probe_ms(path: Path) -> int:
    try:
        out = subprocess.check_output([
            "ffprobe", "-v", "error", "-show_entries", "format=duration",
            "-of", "default=nw=1:nk=1", str(path)
        ], text=True).strip()
        return int(float(out) * 1000)
    except Exception:
        return 0

for scene in config["scenes"]:
    out = out_dir / f"{scene['id']}.mp3"
    if out.exists() and out.stat().st_size > 0:
        item = existing.get(scene["id"], {})
        results.append({
            "id": scene["id"],
            "file": str(out),
            "duration_ms": int(item.get("duration_ms") or probe_ms(out)),
            "bytes": out.stat().st_size,
            "category": scene["category"],
            "shot": scene["shot"],
            "title": scene["title"],
            "text": scene["text"],
        })
        print("SKIP", scene["id"], results[-1]["duration_ms"], "ms", flush=True)
        continue
    cmd = [
        sys.executable,
        str(TTS_SCRIPT),
        "--text", scene["text"],
        "--out", str(out),
        "--voice", config.get("voice", "Chinese (Mandarin)_Gentle_Senior"),
        "--speed", str(config.get("speed", 0.95)),
    ]
    print("TTS", scene["id"], "...", flush=True)
    proc = subprocess.run(cmd, capture_output=True, text=True, encoding="utf-8")
    line = (proc.stdout or "").strip().splitlines()
    payload = {}
    if line:
        try:
            payload = json.loads(line[-1])
        except json.JSONDecodeError:
            payload = {}
    if proc.returncode != 0 or not payload.get("ok"):
        msg = (proc.stdout or "") + (proc.stderr or "")
        if "rate limit" in msg.lower() or "1002" in msg:
            print("RATE LIMIT, wait 35s ...", flush=True)
            time.sleep(35)
            continue
        print("FAILED", scene["id"], proc.returncode, proc.stdout, proc.stderr, file=sys.stderr)
        raise SystemExit(1)
    results.append({
        "id": scene["id"],
        "file": str(out),
        "duration_ms": int(payload.get("audio_length_ms", 0)),
        "bytes": int(payload.get("bytes", 0)),
        "category": scene["category"],
        "shot": scene["shot"],
        "title": scene["title"],
        "text": scene["text"],
    })
    print("  ", payload.get("audio_length_ms"), "ms", flush=True)
    durations_path.write_text(json.dumps(results, ensure_ascii=False, indent=2), encoding="utf-8")
    time.sleep(7)

(ROOT / "tts" / "durations.json").write_text(
    json.dumps(results, ensure_ascii=False, indent=2), encoding="utf-8"
)
total = sum(item["duration_ms"] for item in results) / 1000
print(f"TOTAL {total:.2f}s")
