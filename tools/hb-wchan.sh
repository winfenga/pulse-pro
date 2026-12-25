#!/usr/bin/env bash
# 热线程在干什么（wchan + syscall）
set -u
for t in 24872 24923 24885 24869 24870 24887; do
  w=$(cat /proc/24859/task/$t/wchan 2>/dev/null || echo '?')
  sc=$(awk '{print $1}' /proc/24859/task/$t/syscall 2>/dev/null || echo '?')
  echo "tid=$t wchan=$w syscall=$sc"
done
echo "THREAD_WCHAN_DONE"