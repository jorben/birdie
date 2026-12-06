# 兜底的中文字体

Linux 上没有中文字体时，界面里的中文是整段空白，而不是方框（[W14 发现第 1 条](../../../../docs/m1/02-desktop-spike.md)）。桌面端启动时检查系统有没有中文字体（`fc-list :lang=zh`），没有就注册这里的子集字体（`internal/desktop/ui/fonts.go`）。macOS 和 Windows 一定自带中文字体，不注册。

| 文件 | 内容 |
| --- | --- |
| `NotoSansSC-Subset.otf` | Noto Sans SC Regular 2.004 的子集，约 800 KB |
| `OFL.txt` | 字体的许可证（SIL Open Font License 1.1） |
| `subset.py` | 生成子集的脚本 |

子集包含 GB 2312 的一级汉字（3,755 个，日常文字基本都在里面，用户自己输入的 provider 名、路由组名也能显示）、常用标点和全角字符，再加上 `zh-Hans.json` 里出现的每个字。文案里加了不在子集里的字时，`TestFallbackFontCoversCatalog` 会失败，照下面重新生成：

```sh
# 源字体：https://github.com/notofonts/noto-cjk 的 Sans/SubsetOTF/SC/NotoSansSC-Regular.otf
# （本次取自 f8d1575，SHA-256 faa6c9df652116dde789d351359f3d7e5d2285a2b2a1f04a2d7244df706d5ea9）
python3 -m venv /tmp/ftvenv && /tmp/ftvenv/bin/pip install fonttools
/tmp/ftvenv/bin/python -I internal/desktop/ui/fonts/subset.py NotoSansSC-Regular.otf \
  internal/desktop/locales/zh-Hans.json internal/desktop/ui/fonts/NotoSansSC-Subset.otf
```
