#!/bin/bash
# SPDX-License-Identifier: GPL-3.0-or-later
# sheet.sh <scene> [n] → /tmp/orbit-demo/cs-<scene>.png: n evenly spaced frames, tiled
d=./demo/clips/pc/$1; n=${2:-10}
files=($(ls $d/*.jpg)); t=${#files[@]}; args=()
for ((i=0;i<n;i++)); do args+=(-i "${files[$((i*(t-1)/(n-1)))]}"); done
ffmpeg -loglevel error -y "${args[@]}" -filter_complex "$(for ((i=0;i<n;i++)); do printf "[$i:v]scale=280:-1[s$i];"; done)$(for ((i=0;i<n;i++)); do printf "[s$i]"; done)hstack=inputs=$n" /tmp/orbit-demo/cs-$1.png
