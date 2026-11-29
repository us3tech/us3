#!/bin/sh
# usage: rasterize.sh TOOL SVG "SIZES"
set -e
dir=build/desktop/$1
mkdir -p "$dir"
for z in $3; do
	rsvg-convert -w "$z" -h "$z" "$2" -o "$dir/app-$z.png"
done
