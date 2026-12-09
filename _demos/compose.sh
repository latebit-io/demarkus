#!/usr/bin/env bash
# Usage: compose.sh memory|promote|library. Writes out/demo-<name>.gif.
set -euo pipefail
cd "$(dirname "$0")/out"

dur() { ffprobe -v error -show_entries format=duration -of csv=p=0 "$1"; }
sub() { python3 -c "print(round($1 - $2, 2))"; }

# Encodes $1 (mp4) as GIF $2.
gif() {
  ffmpeg -v error -y -i "$1" -vf "palettegen=max_colors=128:stats_mode=diff" palette.png
  ffmpeg -v error -y -i "$1" -i palette.png \
    -lavfi "paletteuse=dither=none:diff_mode=rectangle" -loop 0 "$2"
}

# Prints seconds when promote.mp4 first matches promote-gate.png.
gate_start() {
  ffmpeg -v error -y -i promote.mp4 -vf "fps=2,crop=1200:120:0:620,format=gray" -f rawvideo frames.gray
  ffmpeg -v error -y -i promote-gate.png -vf "crop=1200:120:0:620,format=gray" -f rawvideo gate.gray
  python3 - <<'PY'
n = 1200 * 120
g = open("gate.gray", "rb").read()
f = open("frames.gray", "rb").read()
for i in range(len(f) // n):
    fr = f[i * n:(i + 1) * n]
    if sum(abs(a - b) for a, b in zip(fr[::7], g[::7])) / (n / 7) < 3:
        print(i / 2)
        break
else:
    raise SystemExit("gate frame not found")
PY
}

case "${1:-}" in
memory)
  d1=$(dur memory-1.mp4); d2=$(dur memory-2.mp4)
  e1=$(sub "$d1" 6); e2=$(sub "$d2" 8)
  ffmpeg -v error -y -i memory-1.mp4 -i memory-2.mp4 -filter_complex "\
[0:v]trim=0:$e1,setpts=(PTS-STARTPTS)/2[a];[0:v]trim=$e1:$d1,setpts=PTS-STARTPTS[b];\
[1:v]trim=0:$e2,setpts=(PTS-STARTPTS)/2[c];[1:v]trim=$e2:$d2,setpts=PTS-STARTPTS[d];\
[a][b][c][d]concat=n=4:v=1:a=0,fps=12[v]" -map "[v]" -c:v libx264 -crf 18 -pix_fmt yuv420p demo-memory.mp4
  gif demo-memory.mp4 demo-memory.gif
  ;;
promote)
  d=$(dur promote.mp4); g=$(gate_start); e=$(sub "$d" 7)
  g0=$(sub "$g" 1); g1=$(sub "$g" -6.5)
  ffmpeg -v error -y -i promote.mp4 -filter_complex "\
[0:v]trim=0:$g0,setpts=(PTS-STARTPTS)/3[a];[0:v]trim=$g0:$g1,setpts=PTS-STARTPTS[b];\
[0:v]trim=$g1:$e,setpts=(PTS-STARTPTS)/2[c];[0:v]trim=$e:$d,setpts=PTS-STARTPTS[d];\
[a][b][c][d]concat=n=4:v=1:a=0,fps=12[v]" -map "[v]" -c:v libx264 -crf 18 -pix_fmt yuv420p demo-promote.mp4
  gif demo-promote.mp4 demo-promote.gif
  ;;
library)
  # Frames: out/library/01.jpg..09.jpg, held for these seconds.
  holds=(2.5 2 2.5 2.8 2.8 1.2 2.8 2.8 4)
  : > library.txt
  for i in "${!holds[@]}"; do
    printf "file 'library/%02d.jpg'\nduration %s\n" $((i + 1)) "${holds[$i]}" >> library.txt
  done
  printf "file 'library/%02d.jpg'\n" "${#holds[@]}" >> library.txt
  ffmpeg -v error -y -f concat -safe 0 -i library.txt \
    -vf "scale=1200:-2:flags=lanczos,fps=10" -c:v libx264 -crf 18 -pix_fmt yuv420p demo-library.mp4
  gif demo-library.mp4 demo-library.gif
  ;;
*)
  echo "usage: compose.sh memory|promote|library" >&2
  exit 2
  ;;
esac
