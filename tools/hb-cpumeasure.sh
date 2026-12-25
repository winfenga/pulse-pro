#!/usr/bin/env bash
# linux 实例当前 CPU 实测（5s 窗口）
set -u
p=24859
a=$(awk '{print $14+$15}' /proc/$p/stat)
sleep 5
b=$(awk '{print $14+$15}' /proc/$p/stat)
echo "linux(:8421) CPU over 5s: $(( (b-a)*100/100/5 ))% of one core (ticks=$((b-a)))"
awk '{print "utime="$14" stime="$15" total=$(( $14+$15 ))"}' /proc/$p/stat
echo "CPU_MEASURE_DONE"