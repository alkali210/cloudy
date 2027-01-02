<div align="center">

<img src="resources/icon.png" width="128" alt="Cloudy 图标">

# Cloudy Experimental

**原生、轻量的第三方网易云音乐桌面客户端**

[![最新版本](https://img.shields.io/github/v/release/alkali210/cloudy?label=%E6%9C%80%E6%96%B0%E7%89%88%E6%9C%AC&color=e0606a)](https://github.com/alkali210/cloudy/releases/latest)
[![下载量](https://img.shields.io/github/downloads/alkali210/cloudy/total?label=%E4%B8%8B%E8%BD%BD&color=e0606a)](https://github.com/alkali210/cloudy/releases)
[![Stars](https://img.shields.io/github/stars/alkali210/cloudy?label=Stars&color=e0606a)](https://github.com/alkali210/cloudy/stargazers)
![平台](https://img.shields.io/badge/Windows%20%C2%B7%20macOS%20%C2%B7%20Linux-555)
[![许可证](https://img.shields.io/badge/license-AGPL--3.0-555)](LICENSE)

[下载](#下载) · [Fork 更改](#fork-更改) · [界面一览](#界面一览) · [功能](#功能) · [构建](#构建) · [更新日志](CHANGELOG.md)

<img src="docs/media/demo-nowplaying.webp" width="860" alt="正在播放页：歌词逐字点亮，切歌后整页换成新封面的颜色">

</div>

本仓库是基于 [nya-owo/cloudy](https://github.com/nya-owo/cloudy) 的自用 Fork，配套使用 [alkali210/cloudy-netease](https://github.com/alkali210/cloudy-netease) 网易云音乐插件。原项目 Cloudy 由 nya-owo 维护，由 egoist 的 mygo-cloudmusic 修改而来（旧仓库已归档，作者现在的项目是 [egoist/mygo-music](https://github.com/egoist/mygo-music)），用 Go 和 [MyGo](https://github.com/egoist/mygo) 编写。界面全部由应用自己绘制，不用 WebView，Windows 安装包约 20 MB。

本项目与网易云音乐官方无关，音乐版权归各权利人所有。下面画面里的歌曲、歌手、歌单和桌面都是演示用的，并不存在。

## Fork 更改

在跟踪上游 [nya-owo/cloudy](https://github.com/nya-owo/cloudy) 更新的基础上，本 Fork 新增与改进了以下内容：

- **多人一起听**：支持创建、邀请和加入网易云多人一起听房间（与官方移动端互通），按服务端房间时钟同步播放。
  - 区分房主与听众权限：房主可直接切下一首，听众可点歌、顶歌、点赞、撤回本人点播，并在普通多人房对当前点播曲目发起「投票切歌」（配套内置 `cloudy-netease` `0.1.9+`）；屏蔽房间内拖进度条、拖动改序与直接点选跳播，在所有播放控制入口（主栏、迷你窗、托盘、缩略图工具栏、系统媒体键）保持一致。
  - 完整待播队列分页拉取（突破心跳 5 首预览限制），展示每首歌的点歌人或系统推荐标记；点赞、顶歌与投票切歌按单次点播记录防重；在房间内收藏当前播放歌曲时自动上报红心动态（`REDHEART`）。
  - 面板支持「队列 / 聊聊 / 成员」切换：可查看当前房间全部在线成员并点击头像进入个人主页；邀请好友合并全部互关好友与私信联系人，房间内默认折叠且支持搜索。
  - 加固启动、重连、打开面板及重复建房/加房时的多人房间自动恢复，避免误恢复为双人一起听。
- **房间聊天与动态**：可在多人一起听面板的「聊聊」页签或正在播放的「待播清单」下方查看；聊天区可以收起，支持未读计数、上翻历史和给当前歌曲点赞；音源支持发送时（内置 `cloudy-netease` `0.1.6+`），输入文字或表情后按回车或点「发送」即可发言，两个入口共用当前房间的草稿。
- **个人主页关系列表**：在用户主页点击关注或粉丝人数即可浏览对应列表，顶部可切换关注与粉丝、按需翻页并保留返回位置，本人列表标注「互相关注」（配套内置 `cloudy-netease` `0.1.10+`）。
- **Windows 网易云网页链接接管**：「设置 › 系统 › 启动」提供按当前用户接管 `orpheus://` 协议的开关（免管理员权限，关闭或卸载时安全恢复原客户端），支持从网易云网页端与分享页直接唤起 Cloudy 播放、下载或打开歌曲、歌单、专辑、歌手、用户、播客、搜索及多人一起听分享页邀请，外部一起听邀请需手动确认。
- **界面与交互改进**：
  - 首页新增扁平化 1:1 动效封面卡片模式（默认开启，可在「设置 › 外观 › 首页与侧栏」切换「卡片 / 台历」），支持右上角「编辑」浮层拖动排序与增删卡片；台历模式保留鼠标滚轮与触控板翻页及悬停滑出的横排书签；歌单、专辑与推荐等封面卡片播放按钮支持直接暂停与继续当前队列并居中显示图标；主页悬浮液态玻璃播放栏的进度条悬停滑块统一为与播放页一致的圆形。
  - 播放页支持触控板双指横向滑动切换选项卡与选歌墙自由平移；「分析」视图隐藏标题行右侧社交操作按钮以留出完整歌名空间。
  - 歌曲列表（歌单、搜索结果、专辑、歌手页等）支持鼠标中键持续自动滚动（支持点击切换与按住拖动、覆盖链接与行内操作按钮、静止/到边界零额外帧耗）。
  - 播放页评论侧栏直接在当前选项卡右侧打开，不再强制切回歌词页，并为「分析」「选歌」补齐评论入口，同时保留列表滚动位置、搜索词与聊天草稿；播放页展开评论侧栏时鼠标侧键（后退）优先收起评论；歌词自然滚动时隐藏滚动条，保留鼠标悬停与滚轮滚动，并修复同一句歌词暂停续播后逐字微光停滞。
  - 播放进度条（主播放栏、播放页、分析页、迷你窗口与刘海共用）支持平滑弹簧滑行与 GPU 亚像素平移，拖动保持 1:1 跟手，播放推进按像素速度自适应 VSync 帧率（软件渲染与停滞自动退回低频唤醒）。
  - 「设置 › 外观 › 动效与省电」提供可选的全局「帧率限制」（`不限制` / `30` / `60` / `90` / `120` / `144 FPS`），跨所有原生窗口实时生效并联动性能面板。
  - 设置页下拉菜单统一箭头方向与弹出方向；「自定义背景」改为与「自定义材质」一致的内联向下展开抽屉；「设置 › 播放页」顶部预览支持滚动平滑收起并修复吸顶白角漏边；修复歌单「回到顶部」「定位到正在播放」悬浮球点击退场时向右下角跳闪的问题。
  - 适配 Windows 11 窄任务栏高度动态缩放任务栏歌词布局，修复自动隐藏任务栏呼出时任务栏歌词延迟显示或错位跳动；优化浮动按钮与可展开设置行的悬停/按下反馈，消除一起听弹窗首帧错位闪烁并精简一起听头像提示与队列头部文案。
  - 顶部遮罩模糊模式、右键复制单句歌词、歌词滚动条跨边界拖动、任务栏图标连续点击最小化及点击任务栏歌词封面最小化前台窗口已由上游 `1.5.10` / `1.5.15` 吸纳。
- **长歌单渐进式加载与性能优化**：优化大歌单插件 JSON 解析与并发补载（配合 [alkali210/cloudy-netease](https://github.com/alkali210/cloudy-netease) `0.1.10+`），支持首屏秒开与后台无缝衔接播放队列（含失败重试队列缺口原位补齐）；显式关闭音频播放器时注销清理回调以释放切歌残留的音频流，最小化/托盘隐藏满 30 秒后裁剪封面与旧页面缓存并暂停主窗口歌词与舞台布局，减少封面取色、任务栏缩略图与长队列定时保存的临时分配，并将周期性 `perf.log` 采样写盘移出主线程。
- **精简与自用发布链路**：取消内嵌上游赞助头像资源并精简「关于」页（隐藏赞助、交流与反馈及多余发布渠道，补充上游仓库链接）；在发布版中保留「设置 › 插件」管理页与第三方插件安装入口，同时支持自签名内置网易云插件（`0.1.14+`）自动安装与升级、Windows / macOS / Linux 全平台构建（Windows 提供安装版与便携版 ZIP），以及基于 `CHANGELOG.md` 的应用内自动更新与更新公告展示。

## 界面一览

### 封面的颜色，铺满整个播放页

播放页背景会从当前封面取色，换一首歌就换一种气氛。

<img src="docs/media/cover-colors.webp" alt="六首歌的播放页，背景各自取自封面">

背景共有十种，静态还分主色、封面化开、封面流动三种样式。静态、烟雾、丝绸和隐现跟着封面变色，其余默认用自己的配色，也可以打开「颜色跟随封面」。丝绸会被鼠标搅动，低音来时颜色微微起伏；波纹是夏日泳池，鼓点一响荡开一圈水纹；隐现是封面色的流光上浮着一层方格像素，鼓点来时流得更快，像素大小、流速和扭曲都可以自己调。

<img src="docs/media/backdrops.webp" alt="十种播放页背景：丝绸、烟雾、隐现、静态、极光、深海、星空、波纹、光斑、月夜">

### 首页是一本可以翻页的台历

每日推荐、风格推荐、私人雷达、私人 FM、听歌周报各占一页。把卡片往上拉，或点右侧的书签，纸页会朝你翻起。

<img src="docs/media/demo-calendar.webp" alt="首页台历翻页">

### 液态玻璃

播放栏、菜单、弹窗和设置都可以用玻璃材质，封面从下面滑过时会跟着折射、透出颜色。也能按位置分别选液态玻璃或毛玻璃。

<img src="docs/media/demo-glass.webp" alt="首页滚动时，封面从液态玻璃播放栏下面滑过">

玻璃有「透明」「薄玻璃」「普通」「面板」「经典」五款，默认是最通透的「透明」。

<img src="docs/media/glass-looks.webp" alt="同一条播放栏的五款液态玻璃，从上到下：经典、透明、薄玻璃、普通、面板">

设置、音效、音量和桌面歌词里的滑杆是一排刻度（均衡器除外）。设置和音效里的滑杆，拖到默认值附近会自己吸住，双击就回到默认值。

除了「经典」，其余四款都能用它调模糊、折射、底色、鲜艳度、高光和播放栏两侧底色，边拖边看效果。每款各记各的，也能一键恢复默认。

<img src="docs/media/demo-tune.webp" alt="在设置里拖动刻度滑杆，玻璃的模糊、折射、鲜艳度和底色跟着变，双击回到默认值">

### 「律动」视图

有六种歌词效果，动画强度可以选平静、标准或混乱，还能让每个字唱到时迸出火花。

- **流光**：默认样式
- **云阶**：把一句错落地分行弹出
- **倾诉**：拆成几行大字，唱到的字逐渐放大
- **尺素**：整首歌排成一页，字从打字光标后浮上来，最后拉远看全文
- **心象**：一行歌词散成一团字，唱到的字放大、发光，唱过的向外漂开
- **换景**：按段落换布景，目前有「复古纸感」一套：横线纸、线场、剪报拼贴

<img src="docs/media/demo-flow.webp" alt="六种律动歌词依次播放：流光、云阶、倾诉、尺素、心象、换景">

### 去忙别的，歌词留在桌面上

桌面歌词可以横排或竖排，迷你窗口是一张置顶的小封面，歌词直接显示在上面。在 Windows 上，歌词还能放进任务栏的空位里。

<img src="docs/media/desktop.jpg" alt="桌面上的迷你窗口、竖排桌面歌词和任务栏歌词">

### 听得见，也看得见

「分析」页实时显示立体声频谱、频谱瀑布、响度（LUFS）、峰值、速度（BPM）和调性。

<img src="docs/media/demo-analysis.webp" alt="歌曲分析页">

### 设置

播放页、歌词、外观这些页，上方有一张可以直接操作的主画面，改了马上看到效果。下面每一行只有名称和一个控件，说明在鼠标停在名称上时才出现，左上角可以搜索。

<img src="docs/media/settings.jpg" alt="播放页设置：选择背景">

## 功能

<table>
<tr>
<td width="50%" valign="top">

**听歌**

- 逐字歌词，唱到哪亮到哪，长音会放大发光，原文、意译、音译随时切换
- 桌面歌词：横排或竖排，五种样式，配色、字体可选，可锁定，Windows 上全屏时也能显示
- 任务栏歌词（Windows）：显示在任务栏的空位里，支持拖动调整位置，鼠标移上去可以切歌、暂停、点红心，滚轮调音量
- 迷你窗口：置顶小窗，能切歌、拖进度、调音量
- 一起听：和朋友实时同步听同一首歌，对方用手机上的网易云音乐也能加入
- 音效：原声、流行、摇滚、爵士、古典、电子等 9 种预设，10 段均衡器，8D / 360° 环绕，低音、声场、人声、混响可调
- 智能音效按曲风调音，情绪调音按歌曲情绪和歌词调音
- 智能混音：听出两首歌的节奏、鼓点和调性，在合适的地方接歌；可选下载 AI 模型，把鼓、贝斯、人声分开来接
- 音量均衡、无缝播放和淡入淡出
- 独占模式（Windows、macOS）：单独占用声卡，按每首歌的采样率输出
- 听歌识曲（Windows）：听电脑正在播放的声音或麦克风认歌，从听到的位置接着放
- 支持标准到 Hi-Res、超清母带音质，边下边播

</td>
<td width="50%" valign="top">

**发现与管理**

- 风格漫游：语种、心情、场景、曲风可以叠加
- 私人 FM、心动模式、历史日推、听歌周报
- 云盘：上传、删除、读取你上传的歌词
- 下载：按歌手、专辑分文件夹，自定义文件名，写入标签、封面和歌词
- 本地音乐：MP3、FLAC、OGG、WAV、AIFF、DSD，Windows 上还有 M4A、WMA；本地歌曲也能添加到歌单
- 私信、评论、歌曲百科
- 歌单、专辑、搜索结果里批量操作，自己的歌单可以拖动排序

</td>
</tr>
<tr>
<td valign="top">

**界面与动效**

- 面板从按钮里长出来，关闭时收回去
- 封面在卡片和详情页之间飞入飞出
- 深浅色切换时，新主题从按钮处以圆形扩散开
- 主题色自选，也可跟随系统或封面；主界面可以用自己的图片做背景
- 应用图标可选渐变、纯色、暹罗猫或自己的图片
- 中文、英文、日文字体分别设置
- 侧栏可以排序、隐藏
- 省电模式，一键关掉玻璃、微光和动态背景

</td>
<td valign="top">

**好用的小事**

- 任务栏缩略图：封面和播放按钮（Windows）
- 全局快捷键，每一项都能自己录制、单独禁用
- Discord 动态：在资料里显示正在听的歌
- 单实例，开机启动，托盘常驻
- 后台静默时回收内存
- 性能面板：在标题栏显示内存、CPU 和帧率
- 触屏（实验性，仅 Windows）
- 应用内更新，可选镜像源
- 兼容显示模式（Windows）：画面花屏、颜色错乱时打开
- AI 控制：Claude Code、Codex 可通过 [cloudy-dev MCP](mcp/README.md) 操作 Cloudy

</td>
</tr>
</table>

<details>
<summary><b>继承自原项目的功能</b></summary>

- 扫码登录，登录态保存在系统凭据存储中
- 每日推荐、推荐歌单、排行榜、我的歌单
- 搜索单曲、歌手、专辑、歌单、用户与播客，输入时显示搜索建议
- 歌手页、专辑页与用户页
- 播客：浏览、收听、订阅；可在本机把节目转写成字幕（Qwen3-ASR）
- 退出后再打开，从上次的播放队列与进度继续
- 听过的歌曲缓存在本机，再次播放无需等待
- 浅色 / 深色 / 跟随系统

</details>

## 下载

到本仓库 [Releases](https://github.com/alkali210/cloudy/releases/latest) 下载（已内置自签名 [alkali210/cloudy-netease](https://github.com/alkali210/cloudy-netease) 网易云插件，支持应用内更新）。`amd64` 是 x64 / Intel，`arm64` 是 ARM64 / Apple 芯片。

| 系统 | 文件 | 说明 |
|---|---|---|
| Windows | `Cloudy-<版本>-<架构>-windows-setup.exe` | 安装版 |
| Windows | `Cloudy-<版本>-<架构>-windows-portable.zip` | 便携版 |
| macOS 13.0+ | `Cloudy-<版本>-<架构>-macos.dmg` | 实验性 |
| Linux | `Cloudy-<版本>-<架构>-linux.deb` | 实验性 |

<details>
<summary><b>Windows</b>：安装时提示「已保护你的电脑」怎么办</summary>

安装包没有代码签名，Windows 可能拦截。点「更多信息」，再选「仍要运行」。

</details>

<details>
<summary><b>macOS</b>：首次打开提示「已损坏」怎么办</summary>

下载对应架构的 `.dmg` 并拖入「应用程序」。安装包没有经过 Apple 签名和公证，首次打开若提示「已损坏，无法打开」，在终端执行一次：

```bash
xattr -cr /Applications/Cloudy.app
```

也可以用一行命令安装最新版，这样装的不会被拦：

```bash
curl -fsSL https://github.com/alkali210/cloudy/releases/latest/download/install.sh | sh
```

未签名的 macOS 构建会把登录态保存在用户数据目录的私有文件（`0600`）中，避免自动更新后反复弹出钥匙串密码或丢失登录。

</details>

<details>
<summary><b>Linux</b>：安装方式与已知限制</summary>

推荐用上面同一行命令安装，装在 `~/.local` 里，不需要 root，之后能在软件里自动更新。需要 GTK 4.14 或更新的版本（Ubuntu 24.04、Debian 13、Fedora 40 起）。Debian / Ubuntu 也可以用 `sudo apt install ./Cloudy-*-linux.deb` 安装 `.deb`，但这样装的版本不能自动更新。声音走 PulseAudio / PipeWire，没有时用 ALSA。登录态存在系统钥匙串，没有钥匙串服务时改存私有文件。

macOS 与 Linux 构建尚未在真机上充分测试，Linux 下以下功能暂不可用或受限：

- Wayland 下窗口位置记不住，全局快捷键要经系统授权，桌面歌词锁定后没有悬停解锁按钮，要从托盘解锁
- 没有听歌识曲、任务栏歌词、任务栏缩略图和独占模式
- 不能选择音频输出设备
- 不能播放 M4A 和 WMA
- 本地音乐文件夹不会自动刷新

</details>

## 构建

需要 Go 1.27.3+。

```bash
go tool mygo dev     # 开发模式运行
go tool mygo build   # 打包到 build/
go test -timeout 45m ./...  # 运行测试（internal/app 超过默认的 10 分钟）
go run ./scripts/testshard       # 只跑 internal/app，分 8 个进程同时跑
```

## 贡献者

<a href="https://github.com/alkali210/cloudy/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=alkali210/cloudy" alt="贡献者">
</a>

## 致谢

- [nya-owo/cloudy](https://github.com/nya-owo/cloudy)：上游项目，本 Fork 基于该仓库开发与维护
- [nya-owo/cloudy-netease](https://github.com/nya-owo/cloudy-netease)：官方网易云音乐插件上游仓库
- [egoist/mygo-music](https://github.com/egoist/mygo-music)：原作者 egoist 现在的项目，Cloudy 修改自它的前身 mygo-cloudmusic（已归档）
- [MyGo](https://github.com/egoist/mygo)：原生 UI 与应用框架
- [Lucide](https://lucide.dev)：部分图标（ISC 许可）
- [NeteaseCloudMusicApi](https://github.com/Binaryify/NeteaseCloudMusicApi)：eapi 加密与登录流程的参考
- [folia-major](https://github.com/chthollyphile/folia-major)：歌词动画效果的参考
- [sherpa-onnx](https://github.com/k2-fsa/sherpa-onnx)、[Qwen3-ASR](https://github.com/QwenLM/Qwen3-ASR) 与 [Silero VAD](https://github.com/snakers4/silero-vad)：本机语音识别
- [Beat This!](https://github.com/CPJKU/beat_this) 与 [HTDemucs](https://github.com/facebookresearch/demucs)：智能混音的节拍识别和人声、乐器分离

## 许可证

[AGPL-3.0](LICENSE)
