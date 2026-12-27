#!/usr/bin/env bash
# m13-cli-debug.sh：CLI 退出码/输出定位（脚本文件避引号链）
echo "== t1: bogus =="
/tmp/pulsed agent bogus
echo "rc=$?"
echo "== t2: snapshot =="
/tmp/pulsed agent snapshot -addr 127.0.0.1:8420 -token demo1234 -scope metrics -pretty=false
echo "rc=$?"
echo "== t3: audit =="
/tmp/pulsed agent audit 3 -addr 127.0.0.1:8420 -token demo1234 -pretty=false | head -c 200
echo
echo "rc=$?"
echo "== t4: file content of cli-out =="
ls -l /tmp/cli-out.txt 2>&1
head -c 200 /tmp/cli-out.txt 2>&1
echo
echo DONE