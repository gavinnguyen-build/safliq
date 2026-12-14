#!/bin/zsh
# Mux each recorded segment with its narration (audio padded with silence to
# the video length), then concatenate into one 1440x900 H.264 MP4.
set -e
cd "$(dirname "$0")"
ids=(01-explore 02-tabs 03-predict 04-newtoken 05-enable 06-add 07-replay 08-positions 09-vault 10-calibration 11-end)
: > list.txt
for id in $ids; do
  vd=$(ffmpeg -i $id.webm -map 0:v -c copy -f null - 2>&1 | grep -o "time=[0-9:.]*" | tail -1 | python3 -c "import sys;h,m,s=sys.stdin.read().strip()[5:].split(':');print(int(h)*3600+int(m)*60+float(s))")
  # Segments whose recording ran past the action (a wait that timed out) are cut to the narration.
  case $id in 03-predict) vd=19.5;; esac
  ad=$(ffprobe -v error -show_entries format=duration -of csv=p=0 $id.aiff)
  # Keep the video, but never cut the narration: hold the last frame if the audio is longer.
  ffmpeg -y -loglevel error -i $id.webm -i $id.aiff \
    -filter_complex "[0:v]fps=30,scale=1440:900:force_original_aspect_ratio=decrease,pad=1440:900:(ow-iw)/2:(oh-ih)/2,tpad=stop_mode=clone:stop_duration=2,setpts=PTS-STARTPTS[v];[1:a]aresample=48000,adelay=300|300,apad[a]" \
    -map "[v]" -map "[a]" -t $(python3 -c "print(max($vd, $ad + 0.6))") \
    -c:v libx264 -preset medium -crf 20 -pix_fmt yuv420p -c:a aac -b:a 160k -ar 48000 -ac 2 seg-$id.mp4
  echo "file 'seg-$id.mp4'" >> list.txt
  echo "$id video ${vd}s audio ${ad}s"
done
ffmpeg -y -loglevel error -f concat -safe 0 -i list.txt -c copy safliq-demo.mp4
ffprobe -v error -show_entries format=duration -of csv=p=0 safliq-demo.mp4
