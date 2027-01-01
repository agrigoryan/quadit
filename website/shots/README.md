# The website's pictures

Everything in `website/img/` is a screenshot of the real app, taken from a demo workspace, or one of the option pictures in that workspace; `website/video/` is a recording of the real app in that workspace. This folder holds the tools that make them; the Pages workflow leaves it out of the published site.

| File | What it does |
| --- | --- |
| `seed.sh` | Fills a fresh server with the demo workspace "Harbor Studio": three people, three agents named after the programs they run on (Claude, Codex, Antigravity; what they do while Quadit runs them is `stage.ts`'s), the Tidewell project with a cycle, epics, milestones, tasks across statuses, results with evidence, an open decision with a picture per option, answered decisions, a launch plan page with a comment thread on selected words, and a Tide stations database. All made up |
| `art/` | The decision's option pictures (three app icons), made for this workspace with the image generation of the Codex CLI. Original; nothing copied |
| `server.ts` | What `capture.ts` and `video.ts` share: starts `bin/quadit` on a free port with a new, empty data directory and the agents' stand-in programs, runs `seed.sh`, and signs a browser in as the owner: the app's dark theme, device pixel ratio 2, desktop 1440×900 and phone 390×844 |
| `stage.ts` | The agents at work: turns them on, gives the projects a git repository, and plays their day. Quadit runs them as it runs any agent, but the program it starts is the stand-in of the end-to-end tests (`web/e2e/standin.ts`), which plays what each agent says and does here. A script goes to whichever agent starts next, so the stage waits for one start before it asks for another |
| `evening.ts` | Two stories played last, for a screen each: a goal agreed on, built and checked, and an improvement on its ninth try. Quadit merges, checks and measures as it always does; what it measures is a number each try writes into a file, and the hours worked are set afterwards |
| `programs.ts` | What an agent says and does, in the output of each program: Claude Code, Codex, Antigravity |
| `capture.ts` | Takes the screenshots into `raw/` (ignored by git) |
| `optimize.sh` | Turns `raw/*.png` into `website/img/`: AVIF and WebP at full and half size for `srcset`, and a PNG at half size as the fallback. Screens only the repository's README shows (the inbox) get the PNG alone |
| `video.ts` | Records the film at the top of the page into `raw/video/NAME/`, a PNG per frame: one wish in a project's Agent chat, the whole app in frame. Maya asks for an app icon; Claude makes the task and gives it to Antigravity; Antigravity works on it and asks which direction, with a picture per option; the recommended one is picked in the page; Antigravity finishes it and Claude shows it in the chat. `--draft` records the frames and encodes nothing. `--drift` lets the camera lean a little toward each change; `--captions` adds a caption per beat |
| `film.ts` | Films the page with nobody seen operating it: the page scrolls itself, eased, to what comes next; a brief ring marks what just changed; captions, and a camera that can lean in a little by scaling the page itself, so text stays sharp. Films in slow motion, so every frame of the film is a sharp screenshot taken at its own moment |
| `encode-video.sh` | Turns `raw/video/NAME/` into `website/video/`: H.264 MP4 and AV1 WebM at 2880 (`NAME@2x`) and 1440 (`NAME`) wide, and two stills (AVIF, WebP, PNG): `NAME-poster`, the frame given as its second argument (the first when none is), and `NAME-end`, the last. Needs ffmpeg with libx264 and libsvtav1 |
| `og.html` | The 1200×630 sharing picture, rendered to `website/og.png` by `preview.ts` |
| `preview.ts` | Serves `website/`, takes whole-page screenshots at 1440, 768, 390 and 360 pixels wide in both themes into `preview/` (ignored by git), fails if the page scrolls sideways, and with `AXE=` runs axe-core on each |

## Regenerate

From the repository's root, with Go, pnpm, Node 24 or later and ImageMagick 7:

```bash
make build                                   # the binary capture.ts runs
cd web && pnpm exec playwright install chromium && cd ..   # once
node website/shots/capture.ts                # raw/*.png, about four minutes
website/shots/optimize.sh                    # website/img/
node website/shots/video.ts                  # website/video/hero-app*, about two minutes
node website/shots/video.ts --drift          # website/video/hero-app-drift*
node website/shots/video.ts --captions       # website/video/hero-app-captions*
node website/shots/preview.ts                # preview/; with --og, website/og.png too
```

`capture.ts` and `video.ts` never touch another server: each makes its own data directory in the system's temp folder and removes it when done.

To check accessibility as well, fetch axe-core (`npm pack axe-core`, then unpack it) and run `AXE=path/to/axe.min.js node website/shots/preview.ts`.

When the app's screens change, run the three steps again and look at `preview/` before committing the new `website/img/`. If a screenshot fails to find something, the app's labels changed: `capture.ts` finds things by role and name, as the end-to-end tests do.

The film is made the same way and plays the same story each time. After recording, `video.ts` prints when each beat starts; look at a few frames (`ffmpeg -ss 6.6 -i website/video/hero-app@2x.mp4 -frames:v 1 still.png`) before committing. To try other encoder settings on the same recording, run `website/shots/encode-video.sh hero-app FRAME` alone, with the frame the poster is made from.

## Preview the site

```bash
python3 -m http.server -d website 8000       # http://localhost:8000
```
