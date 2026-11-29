#!/usr/bin/env python3
"""Build the shared timeline and the final narration/BGM audio bed."""
import json
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parent
GAP = 0.7
FPS = 30

items = json.loads((ROOT / "tts" / "durations.json").read_text(encoding="utf-8"))
gap_ms = int(GAP * 1000)

scenes = []
cursor = 0.0
for item in items:
    audio = item["duration_ms"] / 1000
    scenes.append({
        **item,
        "audioStart": round(cursor, 3),
        "audioDuration": round(audio, 3),
        "start": round(cursor, 3),
        "duration": round(audio + GAP, 3),
        "end": round(cursor + audio + GAP, 3),
    })
    cursor += audio + GAP
total = round(cursor, 3)

timeline = {
    "fps": FPS,
    "gap": GAP,
    "duration": total,
    "width": 1920,
    "height": 1080,
    "scenes": scenes,
}
(ROOT / "timeline.json").write_text(json.dumps(timeline, ensure_ascii=False, indent=2), encoding="utf-8")
(ROOT / "timeline.js").write_text(
    "window.PROMO = " + json.dumps(timeline, ensure_ascii=False) + ";\n",
    encoding="utf-8",
)
print(f"timeline: {total:.3f}s, {len(scenes)} scenes")

# 0.7s silence
silence = ROOT / "tts" / "_gap.mp3"
subprocess.run([
    "ffmpeg", "-y", "-f", "lavfi", "-i", "anullsrc=r=32000:cl=mono",
    "-t", str(GAP), "-q:a", "9", str(silence)
], check=True, capture_output=True)

# concat list: clip + gap, repeated
concat = ROOT / "tts" / "_concat.txt"
lines = []
for item in items:
    path = Path(item["file"]).resolve()
    lines.append(f"file '{path.as_posix()}'")
    lines.append(f"file '{silence.resolve().as_posix()}'")
concat.write_text("\n".join(lines) + "\n", encoding="utf-8")

narration = ROOT / "audio" / "narration.mp3"
ROOT.joinpath("audio").mkdir(exist_ok=True)
subprocess.run([
    "ffmpeg", "-y", "-f", "concat", "-safe", "0", "-i", str(concat),
    "-c:a", "libmp3lame", "-q:a", "2", str(narration)
], check=True, capture_output=True)

# BGM + narration
final = ROOT / "audio" / "final.m4a"
subprocess.run([
    "ffmpeg", "-y",
    "-i", str(narration),
    "-stream_loop", "-1", "-i", str(ROOT / "audio" / "bgm.mp3"),
    "-filter_complex",
    f"[1:a]volume=0.10,atrim=0:{total},asetpts=PTS-STARTPTS,"
    f"afade=t=in:st=0:d=1.5,afade=t=out:st={max(total-3,0)}:d=3[bg];"
    "[0:a][bg]amix=inputs=2:duration=first:normalize=0[a]",
    "-map", "[a]", "-c:a", "aac", "-b:a", "192k", "-t", str(total), str(final)
], check=True, capture_output=True)

probe = subprocess.check_output([
    "ffprobe", "-v", "error", "-show_entries", "format=duration",
    "-of", "default=nw=1:nk=1", str(final)
], text=True).strip()
print(f"audio: {float(probe):.3f}s -> {final}")
