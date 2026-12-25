import json, urllib.request
d = json.load(urllib.request.urlopen("http://127.0.0.1:8421/api/v1/capabilities?token=wsltest"))
e = [x for x in d["entries"] if x["metricKey"].startswith("ebpf")]
print(len(d["entries"]), "caps total")
for x in e:
    print(x["metricKey"], x["support"], x["source"], "|", x["note"][:70])