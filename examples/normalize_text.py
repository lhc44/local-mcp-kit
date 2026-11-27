import json
import sys

text = " ".join(sys.argv[1].split())
print(json.dumps({"normalized": text}, ensure_ascii=False))
