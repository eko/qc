# CLI

```
qc                      interactive wizard (in a terminal)
qc run <source>         everything: analysis, VMAF (with -r), ladders
qc analyze <file>       technical analysis
qc vmaf <ref> <dist>    VMAF of dist against ref
qc ladder <source>...   per-title ladder (-c h264,av1 for several codecs); several sources: one ladder for all
qc sample <source>...   a sample of the videos: their most complex, representative or easiest scenes, copied
qc model corpus <source or folder>...   measure and describe titles on a grid of resolutions and CRFs, for a ladder model
qc model train <corpus>...    train a ladder model: qc ladder --ladder-model then measures a few probes and predicts the rest,
                              or none at all with --instant
qc model report [corpus]...   an HTML report of a model (--model), of its corpus, or of both
qc version [--check]    versions of qc, Go and libvmaf; --check: the environment
```

Every flag can also be set through a `QC_` environment variable (dashes become
underscores): `QC_FFMPEG=/opt/ffmpeg/bin/ffmpeg`, `QC_PRECISION=0.25`, or in
a [configuration file](#configuration-file).

## Live dashboard

In a terminal, every command draws a live dashboard on stderr:

```
 ◆ qc  run  ·  source.mov                                                 ⏱ 01:12

  ✓  Inspect               120ms  h264 · 1920×1080 · 25 fps · 10m36s
  ✓  Frame analysis          34s  212 shots · SI 38 · TI 11
  ⣷  Ladder · h264       ━━━━━━━━━━━━━━━━━━━━━━  73%  11/15 encodes · ETA 00:14 · probe encodes
  ○  Ladder · av1         waiting

 ╭──────────────────────────────────────────────────────────────────────────╮
 │ probe encodes  last: 360p crf 27 → 360 kb/s, VMAF 64.1   ━━ 1080p ━━ 720p │
 │        100 ┤                                        ⢀⣀⣀⣀⣀⣤⠤⠤⠤⠖⠒⠒⠋⠉⠉      │
 │            ┤                     ⣀⣀⣤⠤⠴⠒⠒⠋⠉⠉                            │
 │         60 ┤     ⣀⣀⡤⠴⠒⠚⠉⠉                                               │
 ╰──────────────────────────────────────────────────────────────────────────╯
 q quit
```

- Each stage shows a spinner, a gradient progress bar, a counter (frames or
  encodes), a rate and an ETA.
- The running stage has a live panel:
  - **VMAF**: the running estimate and its confidence interval on a 0–100
    gauge, updated after each sampling round;
  - **ladder probes**: every probe encode lands on a braille rate-quality
    chart, one colour per resolution;
  - **ladder verification**: predicted vs measured quality of each rung as it
    is verified.
- `q`, `esc` or `ctrl+c` cancel the run (the context is cancelled and
  subprocesses are killed).
- Without a terminal (pipes, CI), or in a background job (`qc run … &`,
  `brew test`), nothing is drawn and output stays clean.

### Plain progress: `--plain`

`--plain` (or `QC_PLAIN=1`) replaces the dashboard by plain lines on stderr,
one per event, without colours nor cursor moves, and nothing is read from
the keyboard: what a container, a CI job or a log file wants. It also
applies in a terminal (`docker run -t`), and `qc` without a command then
prints its help instead of starting the wizard.

```
qc ladder · source.mp4
[1/2] Inspect: started
[1/2] Inspect: done in 0.1s · h264 · 1920×1080 · 25 fps · 10m36s
[2/2] Ladder · h264: started
[2/2] Ladder · h264: 4/15 encodes (26%) after 21.4s · probe encodes
[2/2] Ladder · h264: done in 1m42s · 6 rungs · top 1080p @ 4.68 Mb/s
qc ladder: done in 1m42s
```

Each stage says when it starts and ends (with its summary, or `failed`),
and its progress every ten seconds at most. The reports are unchanged:
stdout, `-o` and `--html`. Without `--plain` and without a terminal, qc
stays silent until its report, as before.

`--quiet` (or `QC_QUIET=1`) is the opposite: no progress at all, in a
terminal either. With `-f json` the only output is the JSON on stdout, and
stderr stays empty unless the command fails.

Charts use braille characters (2×4 dots per cell) and bars use `━`: both are
single-width, so layouts stay aligned in every terminal.

**Charts as pictures.** In a terminal that draws pictures, the
rate-quality chart of a ladder report and the chart comparing codecs are
drawn as pictures instead: smooth lines, sharp text, the colours of the
HTML report, on the terminal's own background (dark or light). Each
resolution is bold in its colour where it is the upper envelope the rungs
are placed on, thin and faint under it; the rungs are numbered as in the
table. qc finds the protocol from the terminal:

| Terminal | Protocol |
|---|---|
| Kitty, Ghostty, Warp | Kitty graphics |
| iTerm2, WezTerm, VS Code, Tabby, Hyper, Rio | iTerm2 inline images |
| any other, inside tmux or screen, or stdout not a terminal | none: the braille charts |

`QC_CHARTS` decides instead: `kitty` or `iterm` (even when stdout is not a
terminal, for `less -R` or a recording), `text` for the braille charts,
`auto` (the default) to detect.

**Live.** In a terminal of the Kitty protocol (Kitty, Ghostty, Warp), the
dashboard of a ladder draws its panel as a picture too, redrawn in place
as the probes land: each probe encoded appears on the plane (the last one
ringed in orange), the curves a model predicts join them, then the rungs
appear numbered and move to their measured point as each is verified.
The picture leaves the screen with the panel. Terminals of the iTerm2
protocol keep the braille panel: their pictures cannot be redrawn in
place.

## Wizard

`qc` without arguments, in a terminal, opens a full-screen wizard:

<p align="center"><img src="assets/wizard.png" alt="The review screen of the qc wizard: every answer, the equivalent command, and Run / Edit a section / Cancel" width="760"></p>

A step indicator runs across the top (**Source › Analysis › Quality ›
Ladder › Outputs › Review**, with a progress rail); sections that the answers
make irrelevant are skipped and shown as such. On terminals of 124 columns
and more, a summary of the answers given so far sits beside the form.

1. **Source**: browse folders for the video. Type to filter, `enter` opens a
   folder or picks a file, `←` goes up. Only video files are listed; the
   highlighted one is described by a quick ffprobe (codec, resolution, frame
   rate, bit depth, duration, SDR or HDR format, audio tracks, size). A file
   ffprobe cannot read, or without a video stream, cannot be picked.
   `space` selects **several videos** (ticked, across folders; `space` again
   takes one out) and `enter` then continues with them: they get [one
   ladder for all of them](ladder.md#12-one-ladder-for-several-videos), and
   the wizard asks only about that ladder (its codecs, no per-shot rungs).
   A video whose format differs from the first one selected is refused;
2. **Analysis**: what to compute: technical analysis, VMAF against a
   reference, streaming ladder, or a **sample** of the video (alone: it is
   another command). With several videos: one ladder for all of them, or a
   sample of them. A sample then asks its length, its scenes (most complex
   and representative, most complex, representative, easiest), its file,
   and for a mix the share of complex scenes
   ([samples](sample.md));
3. **Quality**, for VMAF: the reference (browsed from the folder of the
   source), then the **VMAF mode**: a target precision (± VMAF, adaptive,
   the default), a fixed budget as a share of the frames (5% by default) or
   as clips per scene (2 by default), or exact scoring, each followed by its
   value; then the **metrics** to measure next to VMAF, ticked one by one
   with their CPU cost (defaults pre-ticked: XPSNR, CAMBI, PSNR; untick
   everything for VMAF only), and optional **per-device VMAF** (phone, TV,
   4K). The metrics are also asked for ladders: the verified rungs get the
   same metrics. When the picked video (or the reference) is HDR, how VMAF
   scores it: on the HDR signal or on an SDR tone mapping (`--hdr-metric`),
   with the detected format (HDR10, HLG…) in the question;
4. **Ladder**: the codecs and the digest the ladder is estimated on
   (balanced on the title, its most complex scenes, or evenly spaced:
   `--digest`), then optionally **customise the ladder**:
   - shape: automatic, a number of rungs, or one rung per listed resolution;
   - top and minimum VMAF;
   - bitrate cap (kb/s), encoder preset, 8 or 10-bit, verification on or off,
     probe placement, the [energy](ladder.md#13-energy) tolerance (VMAF a
     rung may lose for a lower resolution) and the power of a CPU core
     (energy in Wh or kWh), per-shot rungs, and AV1 film grain synthesis;
5. **Outputs**: when an NVIDIA GPU is usable with the ffmpeg in use
   (`QC_FFMPEG`, the `QC_CONFIG` file or `PATH`; see [GPU](#nvidia-gpu)),
   whether to use it (`--gpu`); optionally an HTML report; when a ladder is
   built, whether to encode it and where (`--encode-ladder`); and last, when the
   source is analysed or compared, whether to produce an annotated video, and
   where (`--overlay`, see [annotated videos](overlay.md));
6. **Review**: every answer, section by section, with the metadata of the
   videos and the hardware the run uses (the NVIDIA GPU with `--gpu`, Apple
   VideoToolbox on macOS, the CPU elsewhere), and the exact equivalent `qc run`
   command, `qc ladder a b c` for several videos or `qc sample` (wrapped with `\`
   continuations, so it can be copied as it is).
   **Run** (`enter` or `r`), **Edit a section** (`e`, or its number `1`–`5`:
   the section is asked again, with the pages the change calls for, such as
   the reference when VMAF is added) or **Cancel** (`q`).

Keys are shown at the bottom of every page. `esc` goes back a page (or
clears a filter), `shift+tab` back a field, `ctrl+c` quits at any time. The
wizard adapts to light and dark terminals and to their size (80×24 and
more; smaller terminals are asked to grow). Without colours (`NO_COLOR`, or
`TERM=dumb`) or without a UTF-8 locale it draws in ASCII, with brackets
around what is focused. With `ACCESSIBLE=1` (or `TERM=dumb`) it asks plain,
numbered prompts that screen readers can follow, skips the questions that do
not apply, and ends with the same review and choices. The light that sweeps
across the logo at launch (under half a second) stays off without colours, in
the accessible mode, or with `QC_NO_ANIMATION=1`.

Once run is chosen, the wizard prints the equivalent command, only with the
options that differ from the defaults, and runs exactly that command with
the dashboard.

## Flags

### Output (every command)

| Flag | Meaning |
|---|---|
| `-f, --format text\|json` | stdout format (default text) |
| `-o, --output file.json` | also write the full JSON report |
| `--html file.html` | also write a self-contained, interactive HTML report (see [Reports](#reports)) |
| `--ffmpeg`, `--ffprobe` | binaries (default from `PATH`) |
| `--log-level` | debug, info, warn, error |
| `--quiet` | no progress at all, neither dashboard nor lines: the report alone. With `-f json`, stdout holds the JSON and stderr nothing, unless the command fails; `QC_QUIET=1` does the same |
| `--plain` | no live dashboard nor wizard: progress as plain lines on stderr ([details](#plain-progress---plain)); `QC_PLAIN=1` does the same |
| `--cpus N` | CPUs used by qc and the ffmpeg processes it starts: worker counts, libvmaf threads, decoder and encoder threads (default 0: all those of the machine, or of the container's CPU quota). Under 6 CPUs, the steps a ladder would run side by side (the analysis of its digest, its two fast encodes and their scores) run one after the other, each on all of them: an instant ladder of an hour-long title then uses 1.7 cores on average under `--cpus 2`, and takes about 10 s there |
| `--memory 4g` | memory qc and its ffmpeg processes may use (`4g`, `512m`, bytes): fewer clips are scored and fewer probes encoded at once to fit, the results do not change (default: the container's memory limit, if any) — see [resource limits](install.md#resource-limits) |
| `--config file` | [configuration file](#configuration-file) (YAML, TOML or JSON; also `QC_CONFIG`) |

### Configuration file

`--config qc.yaml` (or `QC_CONFIG=qc.yaml`) reads flags from a YAML, TOML or
JSON file, picked by its extension. Keys are the flag names, values are what
the flags take (lists as lists or comma-separated strings, durations as
`2s`):

```yaml
# qc.yaml
ffmpeg: /opt/ffmpeg/bin/ffmpeg
codecs: [h264, av1]
heights: [1080, 720, 540, 360]
precision: 0.25
metrics: [xpsnr, cambi]
encode-bit-depth: 10
fast: true            # analyze only: each command reads the keys it has
loudness-target: atsc # analyze and run
```

A value set in several places is taken, in order, from the command line,
the `QC_` environment variable, the file, then the flag default: `qc run
source.mov --config qc.yaml --codecs hevc` builds an HEVC ladder only. One
file can serve every command: each reads the keys of its own flags and
ignores the others. An unknown key (a typo) or an invalid value is an
error naming the file and the key, before any work. A precision set in the
file counts as given, like `--precision`, and conflicts with `--sample`.

### `sample`

`qc sample <source>... --to <file>` — see [samples](sample.md).

| Flag | Default | Meaning |
|---|---|---|
| `--to file` | required | the sample written; its extension picks the container (`.mkv` takes any codec) |
| `--duration` | 60 | length of the sample in seconds, shared equally between the videos; scenes are whole GOPs, so about that long |
| `--scenes` | mixed | `top` (most complex), `mixed` (complex and representative), `average` (representative of each video) or `easy` |
| `--top-share` | 0.5 | share of a mixed sample given to the most complex scenes, between 0 and 1 |
| `--piece` | 2 | least length of a scene in seconds: GOPs are joined until they reach it |
| `-o`, `-f json` | | the report: every scene taken, with its SI and TI, and the check of the file |

### `model`

`qc model corpus <source or folder>... --to corpus.jsonl` measures titles (a
folder stands for every video in it and in its subfolders) for a ladder
model; `qc model train <corpus.jsonl>... --to model.json` trains it;
`qc model report [corpus.jsonl]... [--model model.json] --to report.html`
writes a page showing what the model is worth and what its corpus holds
(the errors of its designs, across the grid and by title; the corpus as
surfaces to turn, its curves and its coverage) — see
[model probing](ladder.md#probes-completed-by-a-model), and the
[step-by-step guide](model.md).

| Flag | Default | Meaning |
|---|---|---|
| `--to file` | required | `corpus`: the JSON-lines file the measurements are added to (encodes it already holds are skipped: a run resumes, titles and codecs can be added later); `train`: the model written; `report`: the HTML page |
| `--model file` (`report`) | none | the model to report; its codec and preset are then those of the corpus read |
| `-c`, `--codec` | h264 | codec of the encodes, and of the model; `report`: of the corpus, without `--model` |
| `--preset` | the codec's ladder preset | encoder preset of the encodes, and of the model |
| `--segments` (`corpus`) | 60 | segments of 2 s measured in each title, taken evenly across it |
| `--heights` (`corpus`) | 2160…270 | resolutions of the grid; heights above the source are dropped |
| `--crf-count` (`corpus`) | 0 (the codec's grid: 11 CRFs for H.264, 9 for AV1) | number of CRFs of the grid, spread evenly over the codec's range (13 to 48 for H.264, 16 to 63 for AV1); in place of `--crfs`. One count for a whole corpus |
| `--crfs` (`corpus`) | the codec's probe CRFs, the half steps between them and one step beyond; for AV1 also CRF 63, the highest of SVT-AV1 | CRFs of the grid |
| `--anchor-crfs` (`train`) | halfway between the codec's probe CRFs | the two CRFs the probes of a model are measured at, alternating between resolutions |

### `run`

| Flag | Meaning |
|---|---|
| `-r, --reference file` | also measure the VMAF of the source against this reference |
| `--codecs h264,hevc,av1` | ladders to build (default h264; empty to skip) |
| `--skip-analysis` | skip the frame analysis (and its audio analysis) |
| plus the audio, VMAF and ladder flags below | |

### `analyze`

| Flag | Default | Meaning |
|---|---|---|
| `--fast` | off | container and bitstream only, no decoding (< 1 s) |
| `--bitrate-interval` | 1s | bucket of the bitrate series |
| `--peak-window` | 1s | sliding window of the peak bitrate |
| `--no-motion` | off | skip the camera motion analysis ([analysis](analysis.md#camera-motion-analyzemotion)) |
| `--audio` | off | analyse the audio even with `--fast` (it is then decoded) |
| plus the audio flags below | | |

### Audio (`analyze`, `run`)

Loudness and defects of the audio tracks, decoded while the frames are
([audio.md](audio.md)). Not with `--fast` unless `--audio`.

| Flag | Default | Meaning |
|---|---|---|
| `--no-audio` | off | skip the audio analysis |
| `--loudness-target` | ebu | `ebu` (-23 LUFS ±0.5, ≤ -1 dBTP), `ebu-live` (±1), `atsc` (-24 LKFS ±2, ≤ -2 dBTP), `streaming` (-16 ±1, ≤ -1 dBTP), `streaming-14`, or a loudness in LUFS (`-16`: ±1 LU, ≤ -1 dBTP) |
| `--audio-tracks` | all | `all`, `default` (the track flagged default, else the first), or audio track numbers from 0, as ffmpeg's `0:a:N` (`0,2`) |
| `--silence-threshold` | -60 | level (dBFS) at or under which a 10 ms window is silent |
| `--silence-duration` | 2s | shortest silence reported (leading and trailing silences are measured whatever their length) |

### VMAF (`vmaf`, `run`)

| Flag | Default | Meaning |
|---|---|---|
| `--exact` | off | score every frame |
| `--precision` | 0.5 | target half-width of the 95% CI: the sampling error against scoring every frame, not the uncertainty of VMAF itself ([details](vmaf.md#what-the-interval-is-and-is-not)) |
| `--max-share` | 0.4 | above this share of frames, score every frame instead |
| `--sample` | none | fixed budget instead of a precision, scored in one round: a share of the frames (`5%`) or clips per scene (`2/scene`, also `2-per-scene`); reports the interval reached; excludes `--exact` and `--precision` — see [fixed budgets](vmaf.md#fixed-budgets---sample) |
| `--model` | auto | `auto`, a model name, a `.json` path or a built-in version |
| `--model-dir` | Homebrew/`/usr/local`/`/usr` model dirs | where model files are searched |
| `--vmaf-bit-depth` | 0 (auto) | 8 or 10 |
| `--workers` | 0 (half the CPUs) | clips scored concurrently |
| `--metrics` | xpsnr,cambi,psnr | metrics measured on the frames VMAF decodes, each with its own CI: `xpsnr`, `cambi`, `psnr`, `psnr-hvs`, `ssim`, `ms-ssim`, `ciede2000`, `ssimulacra2` (an independent [second opinion](vmaf.md#ssimulacra2-a-second-opinion), SDR or `--hdr-metric tonemap`); `--metrics=` for VMAF only. The defaults add about 5% of CPU to an exact measurement of a 1080p video; `ssimulacra2`, `ms-ssim` and `ciede2000` cost several times VMAF |
| `--av2-ctc` | off | add the AOM AV2 CTC set: PSNR Y/Cb/Cr and PSNR-YUV 14:1:1, PSNR-HVS, SSIM, MS-SSIM, CIEDE2000, CAMBI (MS-SSIM and CIEDE2000 cost 4× and 9× VMAF) |
| `--devices` | none | also score the VMAF v1 model of `phone`, `tv`, `4k` (HFR variants above 30 fps); `4k` against a 1080p primary is a second pass at 2160p |
| `--hdr-metric` | pq | VMAF on HDR (PQ/HLG) references: `pq` (on the HDR signal, fast, not HDR-calibrated) or `tonemap` (on an SDR BT.709 tone mapping of both videos, slower); HDR references always get wPSNR and ΔE ITP — see [HDR](hdr.md#4-vmaf-on-hdr) |

The costs behind these defaults, and how the primary VMAF is chosen, are in
[the VMAF engine](vmaf.md#5-other-metrics-and-devices).

### Ladder (`ladder`, `run`)

`qc ladder` takes one source, or several for [one ladder for all of
them](ladder.md#12-one-ladder-for-several-videos) (same resolution, frame
rate, bit depth and dynamic range; no `--per-shot`), for one codec or
several (`-c h264,av1`); `qc run` takes one source.

| Flag | Default | Meaning |
|---|---|---|
| `-c, --codec` (ladder only) | h264 | h264, hevc or av1, or several separated by commas (`-c h264,av1`): one ladder each, on the same analysis and digest, compared at equal quality; the reports are then those of a run (JSON: `ladders`) |
| `--model`, `--model-dir` (ladder only; `run` shares the VMAF ones) | auto | VMAF model of the probe measurements |
| `--preset` | codec default | encoder preset of the rungs (their verification and commands) |
| `--probe-preset` | `--preset` | encoder preset of the probe encodes: a much faster one cuts probing, the probes being anchored at `--preset` by encoding the top and bottom rungs ([details](ladder.md#faster-probes-at-another-preset)) |
| `--rungs` | auto | ladder shape: `auto`, a rung count (`6`) or the rung resolutions top first (`1080,720,720,540,360`) — see [ladder shapes](ladder.md#5-rung-selection) |
| `--top-vmaf` | 95 | quality of the top rung (the highest VMAF targeted) |
| `--step` | 6 | VMAF step between rungs |
| `--min-vmaf` | 30 | lowest rung quality |
| `--max-rungs` | 8 | cap of the automatic shape |
| `--min-bitrate`, `--max-bitrate` | 145000, none | bits/s |
| `--heights` | 2160,1440,1080,720,540,360,270 | candidate resolutions |
| `--encode-bit-depth` | 8 | 10 for Main10 encodes |
| `--no-verify` | off | skip the verification encodes |
| `--commands` | off | print each rung's ffmpeg command |
| `--parallel` | 2 | probe encodes run concurrently |
| `--digest-duration` | 0 (40 s) | length of the digest, in seconds: the ladder is estimated on that much of the title, and costs in proportion to it; shared equally between several videos |
| `--digest` | balanced | segments of the digest the ladder is estimated on: `balanced` (one per part of the title, each moved until the digest has the title's SI and TI), `top` (the most complex scenes, one per shot: the ladder of the demanding scenes, with their bitrates, not the title's) or `uniform` (evenly spaced, no analysis); for `balanced` and `top` a standalone `qc ladder` analyses the source first — see [digest](ladder.md#1-digest) |
| `--probing` | adaptive | probe placement: `adaptive` (2 CRFs per resolution, then probes where the rungs and crossovers are least certain), `fixed` (3 per resolution), `model` (a few encodes, the curves completed by `--ladder-model`, the default when one is given) or `predicted` (no encode: `--ladder-model` predicts from the analysis of the digest; `--instant` adds `--digest uniform` and `--no-verify`) — see [probing](ladder.md#adaptive-probing) |
| `--ladder-model` | none | ladder models trained by `qc model train`, one per codec: implies `--probing model`. A few probes are measured and the model predicts the others; a model that does not cover the build (another codec or preset, a source of another height, other `--heights`, 10-bit or film grain) leaves fixed probing, and the report says why — see [model probing](ladder.md#probes-completed-by-a-model) |
| `--instant` | off | with `--ladder-model`: predict the ladder from the analysis of the video, without any probe: a digest taken evenly (`--digest uniform`), its features, the model's prediction, no verification, no challenger probe (a rung past the CRFs of the model's grid is placed on what the model knows). About 4 s instead of minutes (its digest is 20 s long unless `--digest-duration` says another), for the accuracy the model's validation reports — see [instant ladders](ladder.md#from-the-analysis-alone---instant) |
| `--no-encode` | off | with `--instant` or `--probing predicted`: describe the digest without encoding anything, from its frames and from the source's own encode, leaving out the two very fast encodes a prediction otherwise scores. About 2 s instead of 4, for about twice the error, reported with the ladder (2.2 against 1.2 VMAF on 40 titles). It never falls back on probes: without a model trained for it, it fails and says why |
| `--tolerance` | 0 (0.5) | VMAF error the curves may have between probes: adaptive probing adds probes until its curves are within it; a ladder model measures the fewest probes whose mean error on titles it had not seen was within it |
| `--per-shot` | off | add a per-shot version of every rung: one CRF per shot at equal rate-quality slope, same pooled VMAF — see [per-shot](ladder.md#8-per-shot-rungs). The reports then show the per-shot ladder (every shot's CRF, bitrate and VMAF per rung) |
| `--per-shot-resolution` | off | experimental, implies `--per-shot`: each shot also picks its resolution among the rung's and the neighbouring rung resolutions; renditions change resolution mid-stream — see [per-shot resolution](ladder.md#per-shot-resolution-experimental) |
| `--film-grain` | off | AV1 only: `off`, `auto` (detect grain, calibrate the level) or a synthesis level `1`–`50`; fidelity is then scored against a denoised reference; cannot be combined with `--per-shot` on an AV1 ladder — see [film grain](ladder.md#9-film-grain-synthesis-av1) |
| `--metrics`, `--av2-ctc`, `--devices` (ladder only; `run` shares the VMAF ones) | xpsnr,cambi,psnr | measured on the verification encodes of the rungs, next to VMAF: flags banding-limited rungs and rungs VMAF orders differently from XPSNR or SSIMULACRA2 — see [rung quality](ladder.md#rung-quality) |
| `--encode-ladder` | off | a folder: once built, the ladder is encoded on the whole title into `<folder>/<codec>/` (`01-1080p.mp4`, and `01-1080p-pershot.mp4` for per-shot rungs), each rendition then checked against the source; several videos get a folder each (`<folder>/<codec>/<video name>/`) — see [renditions](ladder.md#11-renditions) |
| `--no-rendition-check` | off | skip the check of the renditions against the source (VMAF with its confidence interval, at the VMAF precision) |
| `--energy-tolerance` | 0 | VMAF a rung may lose to energy, below `--step`: each rung keeps its bitrate at the lowest resolution within that much of the best; the report lists the rungs moved and the CPU saved — see [energy](ladder.md#13-energy) |
| `--core-watts` | 0 | watts of a busy CPU core: the energy section of the report gives the ladder's whole-title encode in Wh or kWh, not only in core-hours |
| `--hdr-metric` (ladder only; `run` shares the VMAF one) | pq | how VMAF scores the probes and rungs of an HDR source; HDR sources are always encoded in 10 bits with their colour description and HDR10 metadata — see [HDR ladders](hdr.md#5-hdr-ladders) |

### Annotated video (`analyze`, `vmaf`, `run`)

A copy of the video with the analysis burnt in: [overlay.md](overlay.md).
`vmaf` annotates the distorted video, `analyze` and `run` the source.

| Flag | Default | Meaning |
|---|---|---|
| `--overlay file` | none | write the annotated copy (H.264; MP4, MOV or MKV); ffmpeg's `subtitles` filter (libass) is checked before any work, and the copy cannot overwrite the video it annotates |
| `--overlay-items` | all | parts shown: `time`, `bitrate`, `shots`, `motion`, `siti`, `levels`, `hdr`, `loudness` (or `audio`), `flags`, `quality` (or `vmaf`), `timeline`; items without data are left out |
| `--overlay-height` | 0 (the source's) | height of the copy, even (`720` encodes faster, with the same layout) |
| `--overlay-encoder` | auto | H.264 encoder of the copy: `auto` (VideoToolbox on macOS when it encodes a test frame, NVENC with `--gpu`, x264 otherwise), `x264`, `videotoolbox`, `nvenc`; an explicit hardware encoder is checked before any work ([performance](overlay.md#performance)) |
| `--overlay-workers` | 0 (the encoder's) | segments of the copy rendered at once: 6 with VideoToolbox, 4 with NVENC, a single pass with x264; `1` renders in a single pass |

Per-frame VMAF exists on scored frames only: use `--exact` for a value on
every frame. With `analyze --fast`, the copy shows what the bitstream tells
(time, bitrate, timeline).

### Hardware decoding and NVIDIA GPU

`analyze` takes `--gpu` and `--hwaccel`, `vmaf` adds `--vmaf-backend`,
`ladder` and `run` take all four. Requirements, what runs where and the
validation kit: [gpu.md](gpu.md). VideoToolbox (macOS) needs nothing but
an ffmpeg built with it, as ffmpeg is on macOS
([frame analysis speed](analysis.md#segments-and-hardware-decoding)).

| Flag | Default | Meaning |
|---|---|---|
| `--gpu` | off | use the GPU where available: `--hwaccel cuda`, `--encoder nvenc` for ladders, `--vmaf-backend auto`; flags set explicitly win. ffmpeg's NVIDIA support, the device and each NVENC encoder are checked before any work |
| `--hwaccel` | auto | `auto`: on macOS, VideoToolbox decodes the concurrent segments of a frame analysis and the concurrent runs and segments of a VMAF measurement, the CPU everything else; elsewhere the CPU. `videotoolbox`: VideoToolbox for every decode it can do exactly (H.264 and HEVC in 4:2:0 8/10-bit); `none`: CPU; `cuda`: NVDEC decoding. All give frames identical to a CPU decode, but `cuda-scale`: NVDEC and GPU scaling (not bit-exact). Falls back to the CPU per file |
| `--encoder` | cpu | `nvenc`: ladders with `h264_nvenc`, `hevc_nvenc`, `av1_nvenc` (CQ probes, same engine); not with `--per-shot` or AV1 `--film-grain` |
| `--vmaf-backend` | cpu | `cuda`: VMAF features on the GPU (binaries built with `-tags cuda`; VMAF v0.6.1 family only, VMAF v1 has no CUDA features); `auto`: CUDA when possible, the CPU otherwise, with the reason in the report |

### `version`

| Flag | Default | Meaning |
|---|---|---|
| `--check` | off | also check ffmpeg and ffprobe, the libx264, libx265 and libsvtav1 encoders, NVENC, VideoToolbox and libass for `--overlay` (all optional) and that the default VMAF v1 model loads; exits with an error when a requirement is missing |
| `-f`, `--format` | `text` | `text` or `json` |
| `--model-dir` | the libvmaf model directories | directories searched for the VMAF models |

Paste the output of `qc version --check` in bug reports. See
[install.md](install.md) for the fixes.

## Reports

- **Terminal**: cards, a bitrate chart, SI/TI/luma/frame-size sparklines, a
  timeline of shots, black/frozen segments and keyframes, the hardest shots,
  findings. HDR videos get a format badge and a light level block (MaxCLL,
  MaxFALL, peak and average light over time). Audio tracks get a line each
  (loudness and true peak against the target, loudness range) with their
  short-term loudness. For VMAF: a score gauge with its interval, and quality over time.
  For ladders: the rate-quality chart, the rung table (predicted vs measured),
  the quality of every rung on each video when the ladder is that of several,
  and findings.
- **JSON** (`schemaVersion` 1): the full results. Durations are in seconds, and
  per-frame series are stored as columns. `qc run` writes one document with
  `analysis`, `comparison` and `ladders`.
- **HTML**: one self-contained page per report (or a combined page for
  `qc run`): a single file with its style, script and font inline, no
  external request, so it opens offline and can be mailed or attached as is.

  ![The HTML report of a qc run: verdict, timeline, key numbers, findings](assets/report.png)

  - **Overview**: the title and its facts, then the **verdict** — *Pass*
    (no warning), *Needs attention* (warnings, none blocking) or *Fail* (a
    blocking finding: a silent track, a muted or inverted channel, a true
    peak over the ceiling of the `--loudness-target`, an HDR signal with
    the wrong primaries, matrix or bit depth, a ladder without rungs;
    integrated loudness off its target only needs attention, since the
    right target depends on the delivery) — with
    the count of what to review.
  - **Monitor**: a dark panel opens the page. For a video, a **timeline**
    of lanes on one time axis: shots (as bright as their picture), black,
    frozen, shaky and silent parts, bitrate, detail and motion, light of HDR
    videos, loudness, keyframes; for a comparison, VMAF, every other metric
    and the banded parts. Hover it to read every lane and every chart at that
    instant; drag on it, or click a shot, to zoom all the time charts there;
    *Show all* goes back. Keyboard: arrows move the playhead, Enter zooms on
    the shot, Escape shows all. For a ladder, its **screens drawn to scale**
    next to each rung's bitrate, VMAF, CRF and size per hour.
  - **Key numbers**: duration, resolution, codec, bitrate, shots, camera,
    light, loudness, VMAF ± CI, worst frame, rungs, banding; VMAF on its
    0–100 scale with the 75 and 90 marks, loudness as its distance to the
    target.
  - **Findings**, most severe first, filterable (blocking, warnings, notes,
    passed; passed checks folded), each linking to the section showing it.
    Three or more that say the same thing (banding on every rung) are one
    line, the others behind it.
  - **Areas**: Video, Audio, File, Quality, Codecs, one per ladder, Encoding — listed in a
    sidebar (a scrolling bar on phones) that follows the reading and marks
    the sections with warnings. Sections collapse; methodology notes and
    the reference material (probe encodes, how a ladder was built, encoding
    commands) start collapsed; every section has a link to copy.
    Press `/` (or ⌘K / Ctrl+K) to jump to any section or finding.
  - **Details**: the container and its streams (level, colour signalling,
    HDR metadata, bits per pixel), the bitrate and score distributions, the
    shots by detail and motion, black and frozen pictures, the worst moments
    of an encode with every metric there, the reference and the encode side
    by side; for a ladder, storage and delivery, the prediction against the
    measures, the other metrics of the rungs, every probe, the settings and
    the scenes; for several codecs, their ladders on one chart and their
    bitrates at equal quality.
  - **Charts** (bitrate, frame sizes with keyframes, SI/TI, luma, light
    levels of HDR videos, camera motion, loudness, channel levels and phase
    of each audio track, VMAF, CAMBI, rate-quality, per-shot ladder):
    targets and thresholds are labelled dashed lines (average bitrate, mean
    VMAF, loudness target with its tolerance band, true-peak ceiling,
    MaxCLL/MaxFALL, CAMBI visibility). Hovering shows the exact values at the
    pointer — time as hh:mm:ss.mmm and frame number, every series at that
    time, the other metrics of the same frame under VMAF, the
    black/frozen/banded segment under the cursor — and the same instant on
    every other time chart. Ladder points show bitrate, VMAF (± its
    interval), resolution and CRF, rungs their predicted and measured
    quality. Tooltips read every measured frame, not the drawn average;
    long titles store them gzipped (a two-hour title stays under 3 MB).
  - **Zoom**: drag across a time chart to zoom, double-click (or Reset) to
    go back; all time charts zoom together. Keyboard: focus a chart, arrows
    step frame by frame (Shift ×10), `+`/`-` zoom, Escape resets.
  - **Timestamps** in findings, shot, defect and banding tables zoom the
    charts on their range and highlight it.
  - Legend entries toggle their series; table columns sort and
    tables copy as CSV; encoding commands have copy buttons; the light/dark theme follows the system and
    a toggle remembers the choice; motion is reduced when the system asks.
    Printing (or the print button) gives a clean A4 document: light theme,
    every section and note open, no controls.
  - Without script, the page still shows every chart (static SVG), table,
    finding and command.

  ![Charts of the HTML report in the dark theme, with a tooltip](assets/report-dark.png)

A hidden `--cpuprofile file` flag writes a Go CPU profile of the run.
