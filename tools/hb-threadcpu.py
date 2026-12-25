import os, time, glob

def cpu_ticks(tid):
    with open(f"/proc/24859/task/{tid}/stat") as f:
        s = f.read()
    r = s.rindex(")")
    fields = s[r+2:].split()
    return int(fields[11]) + int(fields[12])  # utime+stime (fields 12,13 -> idx 11,12)

def snap():
    return {t: cpu_ticks(t) for t in os.listdir("/proc/24859/task")}

a = snap()
time.sleep(5)
b = snap()
for t in sorted(b, key=int):
    d = b[t] - a.get(t, 0)
    if d > 0:
        name = open(f"/proc/24859/task/{t}/comm").read().strip()
        print(f"tid={t} cpu5s={d*20}% of core  ({name})")
print("THREAD_CPU2_DONE")