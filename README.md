# CreatorMeta

A standalone, request-driven Plex TV metadata provider for public YouTube videos, channels and playlists. Plex scans the library. CreatorMeta reads match requests and returns metadata over HTTP. It needs no media mount, Plex login, system-wide yt-dlp, Python runtime or connection to a library manager.

Choose one deployment on the Plex host. All use port 18476 by default. For an existing native install, stay with systemd to preserve your cache and configuration.

## Legacy TV bundle

On Plex servers that still support legacy agents, you can use **CreatorMeta Agent** instead of the HTTP provider. Install one agent per library. Switching agent types may require a rematch because legacy Plex IDs differ from HTTP GUIDs.

From the repository root on the Plex host run

```sh
sudo ./install-plugin.sh
```

The installer copies CreatorMeta.bundle into the native Linux Plex Plug-ins directory and backs up the previous bundle. For a container, use `sudo ./install-plugin.sh --plugins "/absolute/host/path/to/Plug-ins"` on the Plex configuration bind mount. Restart Plex when convenient. Choose a TV Shows library with **Plex Series Scanner** and **CreatorMeta Agent** if available.

The plugin runs independently of the Go service. Put a bracketed YouTube channel or playlist ID in the series folder and an 11-character video ID in brackets in each episode filename. The scanner must expose filenames during matching. Without an API key the agent uses recent YouTube feeds and oEmbed. For older episodes and channel artwork, configure the optional YouTube Data API key separately in Plex's agent preferences. Only the HTTP service manages yt-dlp. Use `python3 -m unittest discover -s tests` for offline scanner fixtures.

## Replace an existing TubeMeta systemd installation

CreatorMeta serves the **Content Creators** TV Shows library. Keep the existing provider URL and Plex identifier `tv.plex.agents.custom.kladhest.tubemeta` to preserve GUIDs. This version supports YouTube channels and playlists. Vimeo and Twitch are future integrations.

For the original systemd installer, back up your settings and cache first. Use the migration flag once, in place of a normal first install.

```sh
sudo git clone https://github.com/kladhest-se/CreatorMeta.git /opt/creatormeta
cd /opt/creatormeta
sudo ./install.sh --migrate-tubemeta
curl -fsS http://127.0.0.1:18476/health
```

The installer builds first, imports the existing key if the new settings file is absent, stops TubeMeta and copies matches.json. It checks the provider endpoint before disabling the old service. The old checkout and data remain available. The managed helper downloads again. For rollback, run `sudo systemctl disable --now creatormeta` followed by `sudo systemctl enable --now tubemeta`. Never run both on the same port. For subsequent CreatorMeta upgrades use the normal installer below.

For a Docker migration, stop the old container first and point CREATORMETA_DATA at the existing bind mount with the same UID and GID, or copy matches.json into the new volume. Retain the same YouTube key.

## Native Linux with systemd (openSUSE Leap 16)

For a fresh checkout run

```sh
sudo git clone https://github.com/kladhest-se/CreatorMeta.git /opt/creatormeta
cd /opt/creatormeta
```

From a trusted checkout on the host running Plex, run

```sh
sudo ./install.sh
curl http://127.0.0.1:18476/health
```

The installer builds from source, installs missing Go and curl dependencies using zypper, and enables and starts creatormeta.service. It does not prompt for configuration. On updates, run `sudo git pull --ff-only` and repeat the install command. Existing keys are preserved. Older /etc/creatormeta.json, app credentials, media scans and cache.json are no longer used. Files from earlier installs are left in place.

Check the service and logs with `sudo systemctl status creatormeta` and `sudo journalctl -u creatormeta -f`. On other systemd distributions install the build and runtime dependencies below before running the installer.

## Manual Linux installation without systemd

Use a regular unprivileged user on glibc Linux. Install Git, Go 1.23+, curl and CA certificates. Clone the repository into a writable directory. From the checkout run

```sh
mkdir -p "$HOME/.local/bin" "$HOME/.local/share/creatormeta"
CGO_ENABLED=0 go build -trimpath -o "$HOME/.local/bin/creatormeta" .
CREATORMETA_YTDLP=auto "$HOME/.local/bin/creatormeta" -data "$HOME/.local/share/creatormeta" -listen 127.0.0.1:18476
```

This runs in the foreground. Stop with Ctrl+C. To upgrade, pull the latest source and repeat the build and launch commands. The optional key is read from the process environment. For offline fixtures, put examples/catalog.json in the data directory as catalog.json before launch.

## Docker Compose

Install Docker Engine and the Compose v2 plugin, then clone the repository into a writable directory. Docker builds CreatorMeta from source. No Go installation or media mount is needed on the host.

For a bind mount, set `CREATORMETA_DATA=./data` in .env. The directory must be writable by the container user. Set CREATORMETA_UID and CREATORMETA_GID to match its owner if needed. Fresh installs use a Docker-managed volume with UID and GID 10001.

Optionally create a private .env file with `touch .env && chmod 600 .env` and edit it to add `YOUTUBE_API_KEY=your_key_here`. Keep it out of Git. From the checkout run

```sh
docker compose config -q
docker compose up -d --build
docker compose ps
docker compose logs --tail=50 creatormeta
curl -fsS http://127.0.0.1:18476/health
```

For Plex on the host use `http://127.0.0.1:18476/tv`. For Plex in another container, attach both services to the same private Docker network and register `http://creatormeta:18476/tv` instead. Loopback inside a separate Plex container points to Plex itself.

To upgrade CreatorMeta, run `git pull --ff-only` and `docker compose up -d --build`. Use `docker compose down` to stop and remove the container while retaining the volume. Avoid the -v option if you want to keep matches and yt-dlp. The health check tests the HTTP server independently of YouTube availability.

## Managed yt-dlp

The Linux service and Docker image enable `CREATORMETA_YTDLP=auto`. CreatorMeta checks [stable releases](https://github.com/yt-dlp/yt-dlp/releases) in the background on startup and every four hours after success, retrying failures after an hour. On first start CreatorMeta downloads yt-dlp automatically. The updater runs entirely in Go, with no external script, GnuPG, cron or separate timer. Plex requests can use the fallback providers during the initial download. The systemd installer puts the executable at `/opt/creatormeta/tools/yt-dlp` and keeps the cache in `/var/lib/creatormeta`. The Git-ignored tools directory uses the creatormeta-tools group and setgid so the service can update it across restarts. Allow the service to traverse /opt/creatormeta. Docker uses /data/tools/yt-dlp. Manual runs default to tools/yt-dlp under the data directory and can set CREATORMETA_TOOLS_DIR to an absolute path. Only the updater and [public signing key](https://github.com/yt-dlp/yt-dlp/blob/master/public.key) are compiled into CreatorMeta. Review and replace yt-dlp.asc if upstream rotates signing keys.

The updater checks the signed SHA-256 manifest, skips unchanged downloads, and checks the new executable with --version before an atomic replacement. It runs under the service account. A failed check leaves the previous binary in place. The tools directory must allow execution. For permission errors inspect `findmnt -T /opt/creatormeta/tools` and the system security logs. Supported builds are Linux x86_64 and aarch64. The Docker image uses glibc.

For uncached video IDs, CreatorMeta tries metadata-only extraction for up to five seconds before falling back to the existing providers. Channel and playlist searches still use the API. No JavaScript runtime is bundled, so some videos may require fallback. The health mode lists yt-dlp once the executable is present. To disable extraction and updates, set `CREATORMETA_YTDLP=off` in /etc/creatormeta-youtube.env and restart the service, or override the container environment. Manual Linux builds also default to automatic updates.

```sh
sudo journalctl -u creatormeta -n 50
curl -fsS http://127.0.0.1:18476/health
```

## Optional YouTube Data API key

Enable YouTube Data API v3 in your own Google Cloud project. Restrict the key to that API. For the systemd installation run

```sh
sudoedit /etc/creatormeta-youtube.env
```

Set `YOUTUBE_API_KEY=your_key_here` in that root-only file, save and run

```sh
sudo systemctl restart creatormeta
curl http://127.0.0.1:18476/health
sudo journalctl -u creatormeta -n 50
```

Health reports the configured mode, not key validity. Do not put keys in URLs, Git, screenshots or shell history. The key goes only to Google's API endpoint. Without a key, CreatorMeta can still use its managed yt-dlp, oEmbed and RSS.

## Plex setup

Plex lists **providers** and **agents** separately. Registering a provider makes it available when creating an agent. The library's **Agent** menu shows the saved agent name.

### 1. Register the provider

In Plex Web, select your server and open **Settings → Metadata Agents**. Under **Metadata Providers**, click **+ Add Provider**, paste the URL below and save. If **CreatorMeta** is already listed, skip to step 2.

```text
http://127.0.0.1:18476/tv
```

This URL assumes Plex can reach the service on its own loopback interface. For separate containers, see [Docker Compose](#docker-compose). Keep the unauthenticated service private.

### 2. Create the agent

Scroll below **Metadata Providers** to **Metadata Agents** and click **+ Add Agent**. In the **Create Metadata Agent** dialog, enter these settings.

| Field | Value |
| --- | --- |
| Title | CreatorMeta |
| Primary metadata provider | CreatorMeta |
| Additional Providers | Plex Local Media (optional, for local artwork and assets) |

1. Under **Additional Providers**, select **Plex Local Media** at the bottom of the dropdown. Leave **Plex Personal Media**, **Plex Series** and **Plex NFO Series** unselected.
2. Click the **+** button to the right of the dropdown. Confirm **Plex Local Media** appears in the list of added providers.
3. Click **Save** and verify that **CreatorMeta** appears under **Metadata Agents**. Refresh Plex Web before reopening the library dialog.

If you run both CreatorMeta and PodMeta, create a separate agent for each. Each agent should use its own provider for matching.

### 3. Assign the agent to Content Creators

1. Click **Add Library → TV Programmes** and name the library **Content Creators**.
2. Under **Add folders**, select the directory containing your content creators (for example, `media-video-creator`).
3. In **Advanced**, choose **Plex TV Series** as the scanner and **CreatorMeta** as the agent. Save the library.

If **CreatorMeta** is missing from the dropdown, confirm it appears in the **Metadata Agents** list below **Metadata Providers**. Refresh Plex Web and reopen the library dialog after saving the agent.

### Verify matching

Scan a test series and check its episode titles and artwork in Plex. The dashboard at `http://127.0.0.1:18476/` shows cached matches. A fresh installation starts empty.

For reliable identification include a bracketed YouTube video ID in the filename and, when possible, a channel or playlist ID in the series folder. Example with a synthetic video ID

```text
Pivot (2018) [UCBHGZpDF2fsqPIPi0pNyuTg]/
  Season 2025/
    Pivot - S2025E01 - Studio tour [AbCdEf12345].mkv
```

Plex must first recognize the episode. The filename hint is optional in the Plex API. It is parsed as text only. If absent, CreatorMeta uses cached series, episode numbers, dates and provider GUIDs. With a key, unmatched titles can also trigger a YouTube channel and playlist search. Ambiguous automatic title searches are withheld. A playlist ID distinguishes it from the channel. Arbitrary local episode numbers cannot always be inferred without a video ID.

- With a key, CreatorMeta requests video details, channel or playlist metadata and available artwork. A series lookup by title or source ID can load the first page of up to 50 entries using batched video requests. It does not crawl entire channel histories.
- If both yt-dlp and API lookup are unavailable or fail, oEmbed supplies a public video's title, uploader and thumbnail. Recent RSS entries can provide descriptions and dates when a channel or playlist ID is known. Unknown titles alone cannot be searched in keyless mode.
- YouTube receives identifiers and, for keyed title searches, the series name. CreatorMeta sends no media files. Plex may request artwork from external hosts.
- Successful requests populate matches.json in the data directory (/var/lib/creatormeta for systemd, /data in Docker). Repeat lookups use cached data and failed searches back off for five minutes. The cache preserves assigned positions. Keep a backup before changing identifiers. Explicit filenames with SxxExx are preferred on initial identification. Otherwise generated positions use publication year or season 1. Plex matching still needs validation with your own library.

### Smoke test

This sends a public video ID to the provider and can populate its cache.

```sh
curl -fsS http://127.0.0.1:18476/tv/library/metadata/matches \
  -H 'Content-Type: application/json' \
  -d '{"type":4,"grandparentTitle":"Rick Astley","parentIndex":1,"index":1,"filename":"Rick Astley/S01E01 [dQw4w9WgXcQ].mp4"}'
```

## Development

Run `go vet ./...`, `go test -race ./...` and `docker compose config -q`. See [Plex provider documentation](https://developer.plex.tv/pms/#section/API-Info/Metadata-Providers).
