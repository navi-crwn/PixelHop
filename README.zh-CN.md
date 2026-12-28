<p align="center">🌐 <a href="README.md">English</a> · <b>简体中文</b> · <a href="README.de.md">Deutsch</a> · <a href="README.id.md">Bahasa Indonesia</a> · <a href="README.ja.md">日本語</a> · <a href="README.pt-BR.md">Português (Brasil)</a> · <a href="README.es.md">Español</a> · <a href="README.fr.md">Français</a> · <a href="README.ru.md">Русский</a></p>

# PixelHop

开源图片托管，一个 Go 程序即可运行。它会在别人看到照片之前，去掉照片里的 GPS 位置和相机信息。内置照片工坊的大部分工具在浏览器里运行，所以照片在你上传之前一直留在你的设备上。

线上地址：[pixel.hel.ink](https://pixel.hel.ink)。短链接使用 [p.hel.ink](https://p.hel.ink)。

<p align="center">
  <a href="https://pixel.hel.ink"><b>试用 pixel.hel.ink</b></a> ·
  <a href="https://navi-crwn.github.io/PixelHop/">网站</a> ·
  <a href="#install">安装</a> ·
  <a href="#api">API</a> ·
  <a href="#upgrading">从 v2 升级</a> ·
  <a href="CHANGELOG.md">更新日志</a> ·
  <a href="SECURITY.md">安全</a>
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go 1.27"/>
  <img src="https://img.shields.io/badge/SQLite-built_in-003B57?style=flat-square&logo=sqlite&logoColor=white" alt="SQLite"/>
  <img src="https://img.shields.io/badge/storage-disk_|_S3-a3e635?style=flat-square" alt="Disk or S3"/>
  <img src="https://img.shields.io/badge/License-MIT-green?style=flat-square" alt="MIT License"/>
  <img src="https://img.shields.io/github/actions/workflow/status/navi-crwn/pixelhop/ci.yml?style=flat-square&label=tests" alt="Tests"/>
</p>

<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/home-dark.webp"><img src="docs/readme/home-light.webp" alt="PixelHop 上传页：访客上传了一张照片，链接已生成，并提示已去掉 GPS 位置、相机信息和拍摄日期" width="100%"></picture></p>

## 它能做什么

- 通过拖放、粘贴、选择文件或链接接收图片、视频和 PDF，并为每个文件生成易读的短链接，例如 `beach-sunset-x7Kp2Q`。
- 去掉照片和视频里的隐藏元数据（各文件类型的具体处理见[删除了什么](#what-gets-removed)）。
- 把多个文件合成一个相册，只需一个链接。
- 内置照片工坊，可在浏览器里压缩、缩放、裁剪、转换格式、打码和识别文字。去除背景和另外三个工具在你的服务器上运行。
- 单个静态程序，内置 SQLite，不需要 PHP、Python、MySQL 或 cron。图片存放在本地磁盘或任何兼容 S3 的存储里。

适合在聊天、论坛或 GitHub 上分享截图和照片的人，想要一个自己掌控的 [ShareX](https://getsharex.com) 上传目标的人，以及在意照片会泄露什么信息的人。

## 截图

<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/image-dark.webp"><img src="docs/readme/image-light.webp" alt="图片页：照片、直链、Markdown、HTML 和 BBCode 的复制按钮、文件信息和二维码" width="100%"></picture></p>

<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/dashboard-dark.webp"><img src="docs/readme/dashboard-light.webp" alt="会员仪表盘：带 HOP 家族的侧边栏、快捷入口，以及带标签筛选的文件网格" width="100%"></picture></p>

<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/album-dark.webp"><img src="docs/readme/album-light.webp" alt="相册页：四张照片，以及复制相册链接、嵌入代码和某一种格式的全部链接的按钮" width="100%"></picture></p>

<p align="center"><picture><source media="(prefers-color-scheme: dark)" srcset="docs/readme/studio-dark.webp"><img src="docs/readme/studio-light.webp" alt="照片工坊中打开的压缩工具：格式、质量、最长边和压缩后的文件大小" width="100%"></picture></p>

这些截图来自本地演示实例，图片均为生成的画面。[`scripts/readme-images.mjs`](scripts/readme-images.mjs) 可以重新生成它们。

<a id="install"></a>

## 安装

安装脚本会检查你的电脑，问几个问题，然后从源码构建 PixelHop。需要 Go 1.27 或更高版本，或者 Docker。

```bash
curl -fsSL https://raw.githubusercontent.com/navi-crwn/PixelHop/main/install.sh | bash
```

已克隆仓库时运行 `./install.sh`。之后用 `./update.sh` 拉取新版本、把数据库复制到 `backups/` 并重新构建；`./uninstall.sh` 会删除程序，但保留你的数据，除非加上 `--purge`。每个脚本都支持 `--yes`（接受默认值）、`--dry-run`（只显示步骤，不执行）和 `--help`。安装脚本可以让 PixelHop 在前台运行，也可以生成 systemd 单元或 Docker Compose 文件；如果你愿意，还可以在旁边装一个 [HOP ID](https://github.com/navi-crwn/HEL.ink) 中心。

也可以手动安装。

**二进制文件**（Linux 和 macOS 提供 amd64 和 arm64，Windows 提供 amd64，见 [Releases](../../releases) 页面）：

```bash
curl -L -o pixelhop https://github.com/navi-crwn/pixelhop/releases/latest/download/pixelhop-linux-amd64
chmod +x pixelhop
PIXELHOP_BASE_URL=https://img.example.com ./pixelhop
```

**Docker：**

```bash
docker run -d --name pixelhop -p 8080:8080 \
  -e PIXELHOP_BASE_URL=https://img.example.com \
  -v pixelhop:/data ghcr.io/navi-crwn/pixelhop:latest
```

镜像以非 root 用户 65532 运行。像上面这样的命名卷可以直接使用；如果用你自己的文件夹，该用户必须能写入。仓库里还有 [`docker-compose.yml`](docker-compose.yml)，它读取 `.env` 文件（复制 `.env.example` 即可），数据保存在 `./data`。首次启动前请运行 `mkdir -p data && sudo chown 65532:65532 data`。

**从源码构建**（Go 1.27 或更高版本）：

```bash
git clone https://github.com/navi-crwn/pixelhop.git && cd pixelhop
make build && ./pixelhop
```

打开 `http://localhost:8080` 并创建账户。第一个账户会成为管理员。也可以在命令行创建：`pixelhop user add you@example.com --admin`。

服务器上装有 `ffmpeg`、`ffprobe` 和 Ghostscript（`gs`）时，会用它们处理视频和 PDF。没有 `ffmpeg` 和 `ffprobe` 时，视频里的位置和其他隐藏数据仍会被清除，但不会有预览图，也不会被压缩。没有 `gs` 时，PDF 按上传时的原样保存。Docker 镜像里一个都没有，所以如果要托管视频或 PDF，请在宿主机上安装，或者自己构建镜像。HEIC 和 AVIF 照片、缩放链接输出 WebP 和 AVIF，以及服务器端的工坊工具，都需要可选的 [`tools/ai-server.py`](tools/ai-server.py)。

<a id="what-gets-removed"></a>

## 删除了什么

PixelHop 只处理文件结构，压缩后的图像数据原样复制，所以画质不变。

3.15 或更早版本保存的图片里，可能还留有手机放在第一张图片后面的第二张图片，并带有自己的位置信息；如果当时服务器没有 `ffmpeg`，视频里也还留有位置。运行一次 `pixelhop clean-media` 即可清除（使用 Docker 时：`docker exec pixelhop /pixelhop clean-media`）。加上 `--dry-run` 只统计数量。服务器可以继续运行，所有链接保持不变。

| 文件 | 处理方式 |
|---|---|
| JPEG | 删除 EXIF（GPS、相机品牌和型号、序列号、拍摄日期）、XMP、IPTC 和注释，以及显示图片不需要的所有其他内容：相机厂商的附加信息，还有手机放在第一张图片后面的第二张图片或短片。色彩配置文件保留。如果 EXIF 标明照片被旋转过，照片会被转正，并以 JPEG 质量 92 重新保存。这是唯一会重新编码像素的情况。 |
| PNG | 只保留显示图片所需的内容，包括动画和色彩配置文件。文本、EXIF、修改时间、未知部分以及图片之后的任何数据都会被删除。 |
| WebP | 只保留显示图片所需的内容，包括动画和色彩配置文件。EXIF、XMP、未知部分以及图片之后的任何数据都会被删除。 |
| GIF | 按上传时的原样保存，不删除任何内容。 |
| BMP | 转换为 PNG。 |
| HEIC, AVIF | 设置好 AI 服务时，转换为转正后的、不含元数据的 JPEG 或 PNG；否则上传会被拒绝。 |
| 视频（MP4、MOV、3GP、WebM、MKV） | 不重新编码就删除位置、日期、相机和编码器标签，既不是画面也不是声音的轨道也会删除。装有 `ffmpeg` 时，只保留第一条视频轨和第一条音轨，随后后台任务会把视频压成 H.264 和 AAC，长边最多 1280 像素，最高 30 帧每秒。 |
| PDF | 装有 Ghostscript 时，文件会被重写以减小体积，如果至少小 10%，就保留较小的版本。标题、作者等文档属性不会被删除。没有 Ghostscript 时，文件按上传时的原样保存。 |

上传完成后，页面会说明删除了哪几类数据。检查按类型进行（GPS 位置、相机信息、拍摄日期、编辑软件、XMP、IPTC、注释、内嵌文本），不会读出具体的值。

## 功能

分享：
- 每个文件都有直链、页面链接、Markdown、HTML、BBCode 和二维码，并带有 Open Graph 标签，所以在 Discord、X 和 WhatsApp 里能正常预览。
- 多个文件可合成相册，标题、描述、封面和顺序之后都能修改。相册可以用 iframe 嵌入其他网站（`/a/{id}/embed`），显示前 60 张缩略图。
- 整个相册可以打包成一个 ZIP 文件下载。无法读取的文件会列在 ZIP 里的 MISSING.txt 中。所有者拿到全部文件，访客只拿到任何持有链接的人都能打开的文件。回收站有“全部恢复”按钮，“我的文件”会把每个文件的标签显示为可点击筛选的小标签。
- 一键复制相册或批量上传的全部链接，可选一种格式。
- 登录后，可以给上传附上工单号和给管理员的备注。访客看不到这些内容。
- 可设置在 10 分钟、1 小时、1 天、7 天、30 天或 90 天后过期。
- 每个文件可以是不公开列出（默认）、仅自己可见或设密码保护。文件可以带内容警告（敏感或成人），访客需先确认才能查看。所有者可以禁止其他网站嵌入自己的图片。
- 标签、搜索，以及仪表盘上的标签筛选。删除的文件会在回收站里保留 7 天。
- 每日浏览量和链到该文件的网站。来源只保存主机名。
- 即时缩放，例如 `/i/photo.jpg?w=800`，生成一次后缓存。
- `/u/username` 的公开主页、oEmbed 和站点地图。

账户：
- 访客可以上传（默认每个文件最大 20 MB，每个地址每天 25 个文件，每个相册 10 张图片），每个文件都有一个私密删除链接，浏览器也会记住它。访客文件默认在 30 天后删除。访客之后在同一浏览器登录，可以把这些文件移到自己的账户。
- 会员有图库（搜索、排序、重命名和批量操作）、存储配额（默认 128 MB）、新手引导卡片，以及把自己上传的所有文件（回收站中的除外）导出为 ZIP 的功能。
- 设置页会列出你登录过的设备，可以退出其他所有设备，还能管理 API 密钥、webhook、个人资料和账户删除。
- 可用邮箱和密码或 Google 登录。设置 `HELINK_URL` 后，只能用 HOP ID（HEL.ink 中心）登录。不设置时，PixelHop 不会联系任何中心，登录和注册表单可以用 Cloudflare Turnstile 保护。

工坊：
- 在浏览器里：压缩、缩放、裁剪、转换（JPG、PNG、WebP，浏览器能编码时还有 AVIF）、调整与旋转、模糊与马赛克、水印、调色板和图片转文字（OCR，自带英语；自行安装后最多 30 种语言，可同时用 5 种）。还能打开 SVG 文件和你已上传的图片。按下“上传结果”之前不会上传任何内容。
- 批处理：对一组图片统一缩放、转换、加水印或运行 AI 步骤，然后下载一个 ZIP，或上传成一个相册。
- 在服务器上，面向已登录用户，需要运行 `tools/ai-server.py`：去除背景、自动人脸模糊、魔术橡皮擦和 2 倍放大。一次处理一张图，有每日上限，不保存任何内容。

开发者工具：
- 使用 Bearer 密钥的 REST API。密钥可以限制为只能上传。有 HOP ID 的成员在 HOP ID 创建密钥（以 `hlk_` 开头），一个密钥可以用于多个 HOP 应用。没有 HOP ID 的账号在设置里创建 `ph_` 密钥。
- 在设置里生成 ShareX 配置文件；PixelHop 2 的 ShareX 配置仍然可用。
- `image.uploaded` 和 `image.deleted` 的 webhook，用 HMAC-SHA256 签名，放在 `X-PixelHop-Signature` 头里。
- 同一个程序里自带命令行上传工具：`pixelhop push *.png --format markdown`。
- [OpenAPI 描述](web/static/openapi.json)（位于 `/static/openapi.json`），以及用于监控的 `/healthz`、`/metrics` 和 `/status`。
- 可以作为应用安装到手机上，并支持接收照片、视频和 PDF 的分享。

运行：
- 单个静态程序、Docker 镜像或 systemd 单元。文件可存放在磁盘或兼容 S3 的存储里（AWS S3、Cloudflare R2、MinIO、Backblaze B2、Wasabi、Contabo）。
- 磁盘剩余空间不足时，上传会自动暂停；`PIXELHOP_READ_ONLY=true` 可在维护期间暂停上传。已经上线的文件继续可用。详见 [docs/UPLOAD-STORAGE.md](docs/UPLOAD-STORAGE.md)。
- 界面有九种语言：English、简体中文、Deutsch、Bahasa Indonesia、日本語、Português (Brasil)、Español、Français 和 Русский。用 `?lang=de` 切换；选择会保存在 cookie 里，不会使用浏览器的语言设置。
- 分享链接可以放在与应用不同的域名上（`PIXELHOP_LINK_URL`）。在 pixel.hel.ink 上，应用位于 pixel.hel.ink，链接仍是 `p.hel.ink/...`。

安全：
- 密码使用 Argon2id。API 密钥和会话令牌以哈希形式保存。
- 表单有跨站提交保护，并发送严格的内容安全策略（CSP）。
- “从链接上传”会检查每个连接解析出的地址，所以无法被指向内网。过大的图片根据文件头直接拒绝，不会先解码。上传有速率限制，客户端 IP 只会取自你列出的代理。IPv6 访客按 /64（一条线路分到的地址段）计数。
- 被管理员下架的文件无法再次上传，因为系统记住了它们的 SHA-256。
- 上传如何处理，以及服务器如何在高负载下保持稳定：[docs/ARCHITECTURE.md](docs/ARCHITECTURE.md)。第 3 版背后的历史：[AUDIT.md](AUDIT.md)。报告漏洞请阅读 [SECURITY.md](SECURITY.md)。

审核：内置的管理页面已在 3.7.0 中移除。每个文件页面都有“举报”按钮。举报队列、隐藏和删除内容、IP 封禁、账户操作、运行时设置和公告栏都由 HOP 控制中心负责，它通过带签名的 `/hop/*` API（HOP 应用协议）与 PixelHop 通信。它需配合 HEL.ink 登录使用，用 `HELINK_SSO_SECRET` 签名，允许的调用方列在 `HOP_ADMIN_CLIENTS` 中（默认 `imperium,helink`）。以这种方式做的每项改动都会写入 `hop_audit` 表。控制中心就是 [Imperium](https://github.com/navi-crwn/Imperium)。独立安装有“举报”按钮、`pixelhop user` 命令（`add`、`passwd`、`admin`、`merge`）和通过 API 使用的管理员额外权限，但没有查看举报队列的界面。

## 设置

设置通过环境变量完成，全部可选。[`.env.example`](.env.example) 列出了常用的变量及其默认值，其余变量见 [`internal/config/config.go`](internal/config/config.go)。下表是最常改动的一部分；完整列表见英文 [README](README.md)。

| 变量 | 默认值 | 作用 |
|---|---|---|
| `PIXELHOP_BASE_URL` | `http://localhost:8080` | 应用的公开地址（登录、上传、仪表盘）。生产环境请用 `https://`，这也会启用安全 cookie |
| `PIXELHOP_LINK_URL` | `PIXELHOP_BASE_URL` | 分享链接使用的另一个域名（图片页、相册页、直链文件）。必须是不同的域名，并且也要能访问到 PixelHop |
| `PIXELHOP_DATA` | `./data` | 数据库，以及本地存储时的图片 |
| `PIXELHOP_MAX_UPLOAD_MB` | `20` | 每张图片的上限 |
| `PIXELHOP_MAX_MEDIA_MB` | `100` | 登录会员每个视频或 PDF 的上限 |
| `PIXELHOP_GUEST_MAX_MB` | `20` | 访客每个文件（任何类型）的上限 |
| `PIXELHOP_GUEST_UPLOADS` | `true` | 允许不登录就上传 |
| `PIXELHOP_GUEST_ALBUM_MAX` | `10` | 访客创建的相册可容纳的图片数（0 = 不限制）；也可在控制中心修改 |
| `PIXELHOP_GUEST_DAILY_MAX` | `25` | 一个访客地址 24 小时内可上传的文件数（0 = 不限制）；也可在控制中心修改 |
| `PIXELHOP_GUEST_TTL_DAYS` | `30` | 新的访客上传保留的天数（0 = 直到删除）；已有文件不受影响；也可在控制中心修改 |
| `PIXELHOP_SHARE_STORAGE` | `true` | 不同的人上传同一张图片时只保存一份文件；各自保留自己的链接、所有者和有效期（false = 每次上传各存一份）；已保存的文件不受影响；也可在控制中心修改 |
| `PIXELHOP_DEFAULT_QUOTA_MB` | `128` | 每个新账户的存储空间；已有账户保留原有配额 |
| `PIXELHOP_REGISTRATION` | `true` | 允许注册新账户 |
| `PIXELHOP_READ_ONLY` | `false` | 维护期间暂停上传 |
| `PIXELHOP_TRUSTED_PROXIES` | - | 你的反向代理的 IP 或 CIDR；如果 Cloudflare 直接连接 PixelHop，则填 `cloudflare` |
| `PIXELHOP_STORAGE`, `S3_ENDPOINT`, `S3_BUCKET`, `S3_ACCESS_KEY`, `S3_SECRET_KEY` | `local` | `local` 或 `s3`；使用 S3 存储时需要其余四项 |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET` | - | 使用 Google 登录 |
| `HELINK_URL`, `HELINK_SSO_SECRET` | - | 使用 HEL.ink 账户登录。密钥至少 32 个字符，且与 HEL.ink 的 `.env` 里的 `PIXELHOP_SSO_SECRET` 相同 |
| `PIXELHOP_CONTROL_URL` | - | HOP 控制中心的地址；打开 `/admin` 的管理员会被转到那里 |
| `TURNSTILE_SITE_KEY`, `TURNSTILE_SECRET_KEY` | - | 在 PixelHop 自己的登录和注册表单上启用 Cloudflare Turnstile。设置了 `HELINK_URL` 时不使用，因为那时不显示这些表单 |
| `PIXELHOP_REMBG_URL` | - | `tools/ai-server.py` 的地址，例如 `http://127.0.0.1:7001` |
| `PIXELHOP_REMBG_PER_DAY` | `30` | 每位会员每天可去除背景的次数。人脸模糊（100）、橡皮擦（30）和放大（10）的限额是固定的 |
| `PIXELHOP_STORE_CLIENTS`, `HOP_STORE_SECRET_<APP>` | - | 可以把文件存入会员图库的应用（FileHop 的“Save to PixelHop”），每个应用使用自己的密钥，至少 32 个字符 |
| `HOP_API_MAX_KEYS` | `10` | 每个账号在本站可创建的 API 密钥数量。已经超过的账号可以保留原有密钥 |
| `HOP_API_PER_MINUTE`, `HOP_API_PER_HOUR` | `60`, `600` | 每个账号的 API 请求数，所有密钥合计（0 = 不限） |
| `HOP_API_WRITES_PER_MINUTE`, `HOP_API_WRITES_PER_HOUR` | `30`, `300` | 其中上传和修改的次数 |

HEL.ink 密钥也可以叫 `HOP_SSO_SECRET_PIXELHOP` 或 `HOP_SSO_SECRET`；轮换密钥时，旧密钥用 `HELINK_SSO_SECRET_PREV`（或 `HOP_SSO_SECRET_PREV`）。

### 反向代理、服务与备份

- [`deploy/nginx.conf`](deploy/nginx.conf) 是反向代理示例。设置 `PIXELHOP_TRUSTED_PROXIES=127.0.0.1`，让 PixelHop 信任 nginx 的 `X-Forwarded-For`。如果 nginx 前面还有 Cloudflare，无需其他设置：PixelHop 会确认连接来自 Cloudflare，再从 `CF-Connecting-IP` 读取访客地址。来自其他地方的这个请求头会被忽略。
- [`deploy/pixelhop.service`](deploy/pixelhop.service) 是加固过的 systemd 单元。[`deploy/pixelhop-ai.service`](deploy/pixelhop-ai.service) 运行可选的 AI 服务，它需要 `rembg`、`opencv-python-headless` 和 `onnxruntime`（见 [`tools/ai-server.py`](tools/ai-server.py) 开头的说明）。
- 备份时复制数据文件夹，或在 PixelHop 运行时执行 `sqlite3 data/pixelhop.db ".backup copy.db"`。`./update.sh` 在每次更新前都会在 `backups/` 里做这样一份副本。如果无法复制，更新会停止；加上 `--no-backup` 则不做副本继续更新。

## 使用方法

1. 打开网站，然后拖放、粘贴（<kbd>Ctrl</kbd>+<kbd>V</kbd>）或输入图片链接。
2. 可选：选择“多久后删除”，以及文件名是否放进链接里。
3. 链接会自动复制。打开它可以看到直链、嵌入代码和二维码。

在任何页面按 `?` 可以查看键盘快捷键。

**ShareX。** 进入设置，API 密钥，创建一个密钥。有 HOP ID 时，按钮会打开 HOP ID：把在那里得到的密钥粘贴到“含有您密钥的 ShareX 配置”中，然后点击“下载”。没有 HOP ID 时，点击“下载带此密钥的 ShareX 配置”。最后打开下载的文件。

**命令行。** 同一个 `pixelhop` 程序可以向任何 PixelHop 服务器上传。`pixelhop login` 会把地址和密钥保存到 `~/.config/pixelhop/client.json`；环境变量 `PIXELHOP_SERVER` 和 `PIXELHOP_KEY` 优先。

```bash
pixelhop login --server https://pixel.hel.ink --key YOUR_KEY
pixelhop push screenshot.png photos/*.jpg --expire 7d --format markdown
```

**手机。** 打开网站并选择“添加到主屏幕”，之后 PixelHop 会出现在分享菜单里。

<a id="api"></a>

## API

```bash
curl -H "Authorization: Bearer YOUR_KEY" -F "file=@holiday.jpg" https://pixel.hel.ink/api/v1/upload
```

| 接口 | 作用 |
|---|---|
| `POST /api/v1/upload` | 上传文件（`file`，可重复）或链接（`url`）。选项：`expire`（`10m`、`1h`、`1d`、`7d`、`30d`、`90d`）、`slug`（`0` 表示链接里不带文件名）、`title`、`note`、`alt`、`album_id`、`album`（`force` 或 `0`）、`listed`、`content_warning`（`sensitive` 或 `adult`）、`warning_reason` |
| `POST /api/v1/uploads`, `PUT /api/v1/uploads/{id}`, `POST /api/v1/uploads/{id}/finish` | 把大文件分成 8 MB 的块上传。未完成的上传会保留 6 小时，重启后也能继续 |
| `GET /api/v1/images` | 你的图片（`page`、`limit`、`q`、`sort`、`kind`、`not_album`） |
| `GET`, `PATCH`, `DELETE /api/v1/images/{id}` | 读取、修改或删除单张图片。`PATCH` 接受 `title`、`alt`、`listed`、`visibility`（`unlisted`、`private`，或 `password` 加 `password`）、`tags`、`content_warning` 和 `warning_reason`。`DELETE` 会把你自己的文件移入回收站（重复调用不会有变化）；加上 `?permanent=1` 则永久删除 |
| `POST /api/v1/images/{id}/restore` | 把文件从回收站恢复 |
| `GET /api/v1/images/{id}/stats` | 每日浏览量和来源网站 |
| `GET`, `POST /api/v1/albums` / `GET`, `PATCH`, `DELETE /api/v1/albums/{id}` | 列出、创建、读取、编辑和删除相册 |
| `GET /api/v1/users/{username}/images` | 公开接口：某人个人主页上的图片 |
| `GET /api/v1/me` | 你的账户和存储用量 |
| `GET /api/v1/me/media` | 你自己的、可在其他页面展示的图片（`type=image`）或 PDF（`type=pdf`）：不含私密、带密码、会过期或带内容警告的文件（`cursor`、`limit`）。也开放给 `PIXELHOP_MEDIA_CLIENTS` 中列出的 HOP 应用（BioHop 的媒体选择器），以服务器间签名代表一位成员调用 |
| `GET /api/v1/stats` | 公开的统计总数和服务器版本 |
| `GET /api/v1/upload-status` | 当前是否接受上传 |
| `POST /api/v1/tools/{remove-background,faces,erase,upscale}` | 服务器 AI 工具（需登录；`file`，擦除还需要 `mask`） |
| `GET /i/{id}.jpg?w=&h=&fit=&format=&q=` | 缩放后的副本，生成一次后缓存。`format=webp` 和 `avif` 需要 AI 服务 |
| `GET /oembed?url=...` | 图片页的 oEmbed |

每个响应的形式都是 `{"success": true, "data": ...}` 或 `{"success": false, "error": "..."}`。默认情况下，一个账号的所有密钥合计每分钟可发送 60 个请求，每小时 600 个，其中上传和修改最多 30 个和 300 个。`RateLimit-*` 响应头会给出剩余次数，429 响应会说明何时可以重试。在浏览器里使用网站不计入。完整参考见任何 PixelHop 服务器上的 [`/docs`](https://pixel.hel.ink/docs)。

<a id="upgrading"></a>

## 从 PixelHop 2 升级

PixelHop 2 是使用 MySQL、Python 虚拟环境和 cron 任务的 PHP 应用，代码保留在 [`v2.3.0-php`](../../tree/v2.3.0-php) 标签里。一条命令就能迁移数据：

```bash
pixelhop import --images /var/www/pichost/data/images.json \
  --mysql "user:pass@tcp(127.0.0.1:3306)/pixelhop" --copy
```

- 用户保留原来的 id、角色、配额和密码。PHP 的 argon2id 哈希会在下次登录时验证并升级。Google 账户保持关联。
- 图片保留原来的 id。加上 `--copy` 时，它们会被下载到 PixelHop 3 的存储里并重新生成缩略图；不加则继续从旧存储桶提供。
- 旧链接继续有效：`/{id}`、`/i/2026/08/27/{id}_original.webp`、`/auth/google-callback`（设置 `GOOGLE_REDIRECT_URI`），以及向 `/api/upload.php` 提交的 ShareX 配置。

重写的原因见 [AUDIT.md](AUDIT.md)。

## 开发

```
cmd/pixelhop/     命令入口：serve、user、import、push、login
internal/app/     Web 服务：页面、API、上传、审核、HOP 应用协议
internal/db/      SQLite 表结构、迁移和查询
internal/imaging/ 类型识别、元数据删除、缩略图
internal/storage/ 本地磁盘、S3（自带 SigV4 签名）、旧版 URL
internal/netsafe/ “从链接上传”的防 SSRF 抓取
internal/video/   没有 ffmpeg 时删除视频的元数据
web/              模板、脚本和九种语言文件，嵌入程序中
docs/             GitHub Pages 网站和 README 图片
scripts/          辅助脚本（README 图片、更新日志数据、HOP 家族检查）
tools/            可选的 AI 服务
deploy/           nginx 和 systemd 示例
```

`make test` 运行 `go vet` 和测试，`make build` 生成 `./pixelhop`。之后 `node --test tests/browser.mjs` 会在 Chrome 中检查页面（需要 `playwright-core`，见文件开头）。`scripts/readme-images.mjs` 根据运行中的实例重新生成 README 截图（见文件开头的说明）。`python3 scripts/build-changelog.py --repo PixelHop` 根据 `CHANGELOG.md`（通俗易懂的语言，每个版本一条）重新生成 `web/changelog.json`，也就是 `/changelog` 页面的数据；它不需要网络，也不需要 `gh`，文件不够通俗或不是最新时 `make check-changelog` 会失败。

## 常见问题

<details><summary>工坊真的是私密的吗？</summary>

编辑在你的设备上用 Canvas 和 WebAssembly 完成。文字识别（PixelHop 自带的 [tesseract.js](https://github.com/naptha/tesseract.js)）同样在你的设备上运行，开箱即可识别英文；要识别其他语言，用 `scripts/ocr-language.sh deu fra jpn` 把模型文件放进 `PIXELHOP_DATA/tessdata`（它从 tessdata 官方来源下载；工坊随后只提供已安装的语言）。去除背景、人脸模糊、橡皮擦和放大在你服务器的 AI 服务（`PIXELHOP_REMBG_URL`）上运行，并需要登录账号，所以这些图片会发送到你的服务器。除此之外，除非你点击上传结果，图片不会被发送到任何地方，工坊也不会从其他网站加载任何内容。
</details>

<details><summary>可以关闭访客上传或注册吗？</summary>

可以。设置 `PIXELHOP_GUEST_UPLOADS=false` 或 `PIXELHOP_REGISTRATION=false`。使用 HOP 控制中心时，也可以在服务器运行期间修改这两项。
</details>

<details><summary>需要多少资源？</summary>

一台小服务器就够了。在 Linux 上，刚启动的 `pixelhop` 进程约占用 60 MB 内存，程序本身约 26 MB。打开图片之前，它会根据文件头算出需要多少内存。同时打开的所有内容共用约 770 MB；放不下的最多等待 45 秒，然后会提示重试。因此，访问量大的服务器请准备 1 GB 内存；如果调高 `PIXELHOP_MAX_MEGAPIXELS`，超过 80 后每增加一百万像素再加 6.4 MB。
</details>

## 自行托管

<!-- self-hosting:start -->
PixelHop 所需的一切都在公开仓库中：不需要私有仓库、令牌或 hel.ink 账户。详细说明见家族指南：[docs/self-hosting.md](https://github.com/navi-crwn/HEL.ink/blob/main/docs/self-hosting.md)（英文）。

| 组件 | 对 PixelHop 而言 | 作用 |
| --- | --- | --- |
| [HEL.ink](https://github.com/navi-crwn/HEL.ink) (中心，HOP ID) | 可选：增加“使用 HOP ID 登录” | 所有应用的账户与登录 |
| [Imperium](https://github.com/navi-crwn/Imperium) | 可选，但 PixelHop 的管理页面在那里 | 整个家族的管理面板；需要中心 |
| 家族字体与浮动图块 | 无需安装：从 `hel.ink/hop-assets` 加载 | 无法访问 hel.ink 时：使用系统字体，没有浮动图块 |

- **安装顺序**：`./install.sh` 会询问 PixelHop 是加入你已在运行的 HOP 中心（`--hub existing`），还是和 PixelHop 一起安装[中心](https://github.com/navi-crwn/HEL.ink)（`--hub new`）。不再提供单独安装 PixelHop 的选项。
- **最少设置**：`PIXELHOP_BASE_URL`; 连接中心时: `HELINK_URL`, `HELINK_SSO_SECRET`; 使用 Imperium 时: `PIXELHOP_CONTROL_URL`。
- **单独运行或加入家族**：PixelHop 可带自己的账户单独运行。连接中心后，用户只能用 HOP ID 登录，并可一次退出所有应用。
- **没有 Imperium 时**：`/admin` 只显示一条说明。可使用 `pixelhop user add` 和签名的 `/hop/*` API（第一个账户就是管理员）。
<!-- self-hosting:end -->

## HOP 家族

PixelHop 属于 HOP 家族：注重隐私、可自托管的开源应用。

<!-- hop-family:start -->
<!-- Generated from HEL.ink resources/hop-assets/apps.source.json; edit there, then run scripts/hop_assets.py build. -->
| App | Address | Repository | What it does |
| --- | --- | --- | --- |
| **HOP ID** | [hel.ink](https://hel.ink) · accounts at `hub.hel.ink` | [navi-crwn/HEL.ink](https://github.com/navi-crwn/HEL.ink) | One account for every HOP app. |
| **LinkHop** | [link.hel.ink](https://link.hel.ink) · `hel.ink/l/…` | [navi-crwn/LinkHop](https://github.com/navi-crwn/LinkHop) | Short links, QR codes and click analytics. |
| **BioHop** | [bio.hel.ink](https://bio.hel.ink) · `hel.ink/b/…` | [navi-crwn/BioHop](https://github.com/navi-crwn/BioHop) | One link-in-bio page for everything you do. |
| **PixelHop** | [pixel.hel.ink](https://pixel.hel.ink) · `p.hel.ink/…` | [navi-crwn/PixelHop](https://github.com/navi-crwn/PixelHop) | Image hosting with albums and direct links. |
| **NoteHop** | [note.hel.ink](https://note.hel.ink) · `n.hel.ink/…` | [navi-crwn/NoteHop](https://github.com/navi-crwn/NoteHop) | Encrypted notes you share with a link. |
| **FileHop** | [file.hel.ink](https://file.hel.ink) | [navi-crwn/FileHop](https://github.com/navi-crwn/FileHop) | Convert files in your browser; nothing is uploaded. |
| **PayHop** | [pay.hel.ink](https://pay.hel.ink) | [navi-crwn/PayHop](https://github.com/navi-crwn/PayHop) | Make a payment QR and split a bill; nothing leaves your browser. |
| **Imperium** | not public-facing: optional, for admins | [navi-crwn/Imperium](https://github.com/navi-crwn/Imperium) | The HOP control panel. |
<!-- hop-family:end -->

## 致谢与许可证

- [MIT](LICENSE.md)，版权归 Ivan Novskies (navi-crwn) 所有。第三方组件列在 [CREDITS.md](CREDITS.md) 中。
- 基于 [Go](https://go.dev)、[modernc.org/sqlite](https://gitlab.com/cznic/sqlite)、[golang.org/x/image](https://pkg.go.dev/golang.org/x/image) 和 [rsc.io/qr](https://pkg.go.dev/rsc.io/qr) 构建。
- 工坊自带 [tesseract.js](https://github.com/naptha/tesseract.js)（Apache-2.0）。去除背景在服务器上运行（rembg，MIT）；不使用也不加载任何 AGPL 代码。

同一作者的其他项目：[Amnesia](https://github.com/navi-crwn/amnesia)，一台在注销时会遗忘一切的 Mac。
