# 生成兜底中文字体的子集（见同目录的 README.md）。
# 用法：subset.py <NotoSansSC-Regular.otf> <zh-Hans.json> <输出的 .otf>
import json, sys, pathlib
from fontTools import subset
src, catalog, out = sys.argv[1], sys.argv[2], sys.argv[3]
chars = set()
def gb(lo_row, hi_row):
    for r in range(lo_row, hi_row + 1):
        for c in range(0xA1, 0xFF):
            try:
                chars.add(bytes([r, c]).decode('gb2312'))
            except UnicodeDecodeError:
                pass
gb(0xA1, 0xA1)  # 标点
gb(0xA3, 0xA3)  # 全角 ASCII
gb(0xB0, 0xD7)  # 一级汉字 3755 个
for v in json.load(open(catalog, encoding='utf-8')).values():
    if isinstance(v, str):
        chars.update(v)
chars = {c for c in chars if ord(c) > 0x7F}
print(len(chars), 'chars', file=sys.stderr)
opts = subset.Options()
opts.hinting = False
opts.desubroutinize = False
opts.layout_features = ['kern', 'palt', 'vert', 'locl']
opts.name_IDs = ['*']
opts.notdef_outline = True
f = subset.load_font(src, opts)
s = subset.Subsetter(opts)
s.populate(unicodes=[ord(c) for c in chars])
s.subset(f)
subset.save_font(f, out, opts)
