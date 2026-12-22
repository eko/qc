# Ladder engine

`qc ladder source -c h264|hevc|av1` builds a **per-title adaptive streaming
ladder**: a set of renditions (resolution, bitrate, encoder settings) chosen
for this title rather than from a static table. Each rung is verified with a
real encode. Given several sources, it builds [one ladder for all of
them](#12-one-ladder-for-several-videos).

```mermaid
flowchart TD
    src[(source)] --> digest["1 · Digest<br/>20 × 2 s segments, one per part of the title,<br/>balanced on its SI and TI (or its most complex scenes)<br/>raw video, source bit depth"]
    digest --> probes["2 · Probe encodes<br/>resolutions × 3 CRFs, fixed 2 s GOP<br/>VMAF ±1 with common random numbers<br/>(or a few, completed by a model)"]
    probes --> curves["3 · Curves<br/>VMAF vs log bitrate per resolution<br/>monotone (isotonic)"]
    curves --> hull["4 · Envelope<br/>best resolution at each bitrate"]
    hull --> rungs["5 · Rung selection<br/>top VMAF 95, step 6, ratios 1.5–2.5"]
    rungs --> settings["6 · Settings<br/>CRF from the curve, VBV cap 2×"]
    settings --> verify["7 · Verification<br/>encode + measure every rung"]
    verify --> calib{"|measured − predicted| > 1.5?"}
    calib -->|yes| fix["secant step on the CRF,<br/>re-encode, re-measure"]
    calib -->|no| out[ladder + ffmpeg commands]
    fix --> out
```

## 1. Digest

Estimating a ladder on the whole title would cost one full encode and one VMAF
measurement per probe. Instead, the engine builds a **digest**: 20 segments of
2 s, concatenated into one file. Titles shorter than 40 s are used whole.

Which segments it takes is what `--digest` decides:

- **`balanced`** (the default) cuts the title into 20 equal parts and takes
  **one segment in each** (systematic sampling, so every part of the title
  is represented), moved inside its part until the frames of the digest
  have, on average, the **spatial and temporal information of the whole
  title** (SI and TI, ITU-T P.910, and √TI: a frame costs less than
  proportionally to its motion). The search is a deterministic coordinate
  descent from the centred segments: one part at a time, the segment moves
  to the start that brings the digest closest to the title. The same title
  always gives the same digest.
- **`uniform`** centres each segment in its part, whatever the content.
- **`top`** takes the **most complex scenes**: the 20 segments where SI × TI
  is highest, one per shot at most (a title with fewer shots gives several
  per shot). The ladder is then that of the demanding scenes, not of the
  title: see [below](#a-digest-of-the-most-complex-scenes).

A uniform digest is one draw of a sample: it can land on the calm half of
every part. On a 10-minute cartoon its 20 segments had a mean TI of 10.4 for
12.0 over the title, and in four encodes of the whole title their frames
cost **11–14% less bitrate than the title's**; those of the balanced digest
(TI 12.0), 1.2–3.3% less. Over digests of every length, balancing about
halves the bitrate error (4.7% against 8.9%), which is what SI and TI can
tell of a frame's cost; on real ladders of that title, the whole title cost
7% more than the balanced digest and 13% more than the uniform one
([validation](validation.md#digest-balanced-or-uniform-benchdigestsim)).
What it buys is the **bitrate** of the rungs (hence `BANDWIDTH`, and where a
`--max-bitrate` cap falls); the quality level of the digest was closer to
the title's on one long title and not on the other, SI and TI explaining
little of a frame's VMAF. Under about 18 segments it buys nothing.

The digest lasts 40 s whatever the title (`--digest-duration` sets another
length; a ladder costs in proportion to it). On a title of an hour, a
balanced digest of 40 s was 2.1% off the title's bitrate where a uniform one
was 13.9% off, and a balanced digest of 4 min did no better (2.7%): once
balanced, a longer digest was not measured to help.

`balanced` and `top` read the **frame analysis** of the source. `qc run` has
already made it; a standalone `qc ladder`, or a run with `--skip-analysis`,
analyses the source first (no audio, no camera motion: 13 s for a 10-minute
1080p title on an M2 Max, whose H.264 ladder went from 2 min 53 s to
3 min 01 s), and `--digest uniform` skips that decode. The JSON report gives
the digest's SI and TI next to the title's (`digest.complexity`). An
analysis without SI and TI, or with frames missing from a part of the title,
leaves uniform segments (`digest.sampling`).

### One digest for every codec

A run with several codecs (`qc run --codecs h264,av1`, or `qc ladder -c
h264,av1`) prepares its source **once**: the first ladder analyses the source and extracts the digest, the
next ones read them. Every codec is then encoded from, and scored against,
the very same file, by construction, and nothing is decoded twice: on a
10-minute title with `--skip-analysis`, the second ladder skipped 20 s of
analysis and 10 s of extraction; on an hour, a minute of analysis.

From the library, `Engine.Prepare` returns what the builds share, passed to
each as `Options.Prepared` and closed after the last one:

```go
prepared, err := engine.Prepare(ctx, "source.mov")
defer prepared.Close() // removes the digest

h264, err := engine.Build(ctx, "source.mov", ladder.Options{Codec: "h264", Prepared: prepared})
av1, err := engine.Build(ctx, "source.mov", ladder.Options{Codec: "av1", Prepared: prepared})
```

Builds asking for other segments (another `--digest`, another length) get
their own digest, on the analysis made once. `pipeline.Runner` does this
for the ladders of a run. `Engine.PrepareProgram` is the same for the
ladders of [several videos](#12-one-ladder-for-several-videos).

### A digest of the most complex scenes

`--digest top` answers another question than the default: not "what does
this title need" but "what do its most demanding scenes need". On the
cartoon its 20 segments had a TI of 29.3 for 12.0 over the title, and their
frames cost **1.7 to 2.1 times the title's bitrate** at a given CRF.

They are the scenes that cost the most, **not the ones that look the
worst**: at 720p and 1080p the same frames score 3.2 to 3.7 VMAF *above*
the title, and only at 360p below it (−0.8). So the rungs, placed where the
busy scenes reach each quality target, leave the calmer rest of the title
under it: on that title the top rung, VMAF 95.06 at 2.17 Mb/s on the digest,
delivered **91.42 at 1.17 Mb/s over the whole title**. Use it to size peak
bitrates and rate caps or to check the action scenes, not as a safety margin
on quality
([validation](validation.md#the-most-complex-scenes---digest-top)).

- The digest is stored as **raw video in a NUT container**, so the ~25
  encodes and measurements that read it pay nothing for decoding. Above 4 GiB
  (e.g. long 4K digests) it is compressed losslessly with FFV1 instead.
- It keeps the **source bit depth** (8 or 10 bits), so 10-bit sources are
  measured at 10 bits.
- `concat` loses the frame rate, so timestamps are rebuilt at the source rate
  (`setpts=N/(rate·TB)`, `-r rate`).
- A balanced or top segment starts a quarter of a frame before its first frame: a
  seek rounding that time either way lands on the same frame, and every
  segment holds the same number of frames.
- Segments are times of the video, from its first frame. Each one is seeked
  with an absolute seek from the video's first frame (the bitstream's first
  presentation time, `-seek_timestamp 1 -ss origin+t`): ffmpeg counts a
  plain `-ss` from the container's start, that of its earliest stream, and
  in a video starting after its audio, or a container starting before 0
  (AAC priming kept by Matroska), every segment would start early by the
  difference.

On a 10-minute cartoon, a digest covering 6.3% of the title predicted each
rung's full-title VMAF within 0.86 points on average (see
[validation](validation.md)).

## 2. Probe encodes

The digest is encoded at every candidate resolution not above the source
(default heights 2160, 1440, 1080, 720, 540, 360, 270; widths keep the aspect
ratio, rounded to even), each at three CRFs chosen so that together they span
roughly VMAF 97 to 40:

| Codec | Encoder | Default preset | Probe CRFs |
|---|---|---|---|
| h264 | libx264 | fast | 20, 27, 34 |
| hevc | libx265 | veryfast | 22, 29, 36 |
| av1 | libsvtav1 | 8 | 28, 40, 52 |

`--encoder nvenc` swaps in NVIDIA's hardware encoders, probed at their own
constant-quality (CQ) values: see [NVENC ladders](gpu.md#nvenc-ladders).

Encodes use a **fixed 2 s GOP** without scene-cut keyframes (x264
`-sc_threshold 0`, x265 `scenecut=0`), as ABR segmenting requires. Probes run
two at a time.

**Curve extensions.** Probes can stop short of the top quality, and two cases
get one extra probe at the lowest CRF − 7:

- the **top resolution**, when it does not reach the top quality, so that the
  top rung is capped by the content and not by the probes;
- the **resolution just below the top rung's**, when it might reach the top
  quality at least 10% cheaper. Its curve is projected past its probes with a
  slope that keeps shrinking as it did between its last two segments (curves
  flatten as quality grows), within 3× its top bitrate, which is what one probe
  can confirm. Easy content often reaches the top quality cheaper at 720p than
  at 1080p: on a 40 s cartoon excerpt, this moved the top rung from 1080p at
  4.35 Mb/s to 720p at 3.35 Mb/s at the same measured quality (−23%). On the
  drama, the projection promised at most a 1% saving and no probe was spent.

**Challenger probes.** A rung can only take a resolution probed at its
bitrate: when the next higher resolution's probes stop above a rung's
bitrate while it still beats the rung's resolution at its lowest probe, the
crossover between the two lies below that probe, unknown, and the rung
falls to the lower resolution by default. Content that compresses well hits
it: on a reality-TV title, the AV1 1080p probes (CRF 28, 40, 52) stopped at
1 Mb/s, and the rungs below took 720p, 540p, 360p and 270p where 1080p and
720p were 30–78% cheaper. Such a rung gets challengers: every higher
resolution in that case, probed at the rung's bitrate (its CRF extrapolated
along its curve; the next CRF when that one was already probed), unless
even the optimistic extension of its curve (its lowest segment, straight
on, where real curves fall faster) does not beat the rung's resolution
there. The rungs are planned again, for up to five rounds. Replays on exact
grids brought that title's AV1 ladder from +37.6% to 0.0% over the optimum,
and its real ladder from +35.5% to +0.1%, for 7–12 more encodes
([validation](validation.md#resolutions-never-compared-ladderreplay)).

Each probe is measured with the [VMAF engine](vmaf.md) at **±1** (a sixth of a
rung step), in budget mode (at most 25% of the digest frames) with a small
pilot (16 clips). Within one encode, quality varies little across the digest,
so this is enough. On top of that, every probe has the same fixed GOPs, hence
the **same strata**, and uses the same seed, hence the **same sampled frames**.
These are *common random numbers*: sampling noise is largely shared between
probes. The **differences** between probes, which decide the curve shapes and
the resolution crossovers, are therefore much more precise than each absolute
value.

### Adaptive probing

The default. Instead of the fixed design (`--probing fixed`), probes are
placed where they reduce the uncertainty of the ladder:

1. **Initial design**: the lowest and highest probe CRFs at every resolution
   (10 encodes for a 1080p source instead of 15). They give each curve its
   level and slope.
2. **Curve model with uncertainty**: each resolution's VMAF is a Bayesian
   **cubic in log bitrate**. Level and slope are left to the data; the
   curvature and cubic terms get a prior fitted on real ladders (quadratic
   coefficient −4.5 ± 2.5 across 27 curves of H.264, HEVC and AV1 ladders,
   cubic ± 1). Each probe weighs by its own measurement half-width. A cubic
   fits a dense 7-CRF grid of every resolution of a real title within 0.1
   VMAF, where linear interpolation between probes 14 CRF apart errs by 4 to
   6. Once two resolutions have three probes, their mean curvature becomes
   the prior of the others (±1.5): curves of one title share their shape.
3. **What must be known**: the ladder is planned on the fitted curves, then
   every rung's quality on its resolution, and every **crossover** where
   another resolution (not above the previous rung's) could beat the rung's
   by more than the tolerance, become quantities with a 95% half-width. A
   higher resolution just below its lowest probe (within one rung ratio) also
   competes: the envelope never extrapolates, so only a probe there can tell
   whether it wins.
4. **Next probes**: the covariance of a Bayesian linear model does not depend
   on the measured values, so the benefit of a probe is known **before
   encoding it**. The next batch (`--parallel` probes, 2 by default) is
   chosen greedily: each pick is the probe, at the position of an uncertain
   quantity, that reduces the summed excess uncertainty most, the later picks
   accounting for the earlier ones.
5. **Stop** when every rung is known within **±0.5 VMAF** (or ±3% bitrate,
   whichever is looser on the curve) and every crossover is settled, or at
   the **budget**: two probes fewer than the fixed design (14 for five
   resolutions), so adaptive probing never costs more.

The uncertainty that drives the probes is the curve's **shape** uncertainty
(computed as if probes were measured almost exactly): measurement noise is
set by `--precision`, and averaging it with more encodes would cost more than
scoring more frames. The half-width reported with each rung
(`predictionError`, "95.1±0.5" in the report) includes the measurement noise
of the probes, taken as independent: with common random numbers it is
pessimistic.

Over 40 titles it needs 6 to 13% fewer encodes than the fixed design, and
its top rung reaches the target where the fixed one, which extends a curve
once, stops short of it (AV1). It is **not faster on the clock**: the encodes
it adds are the slow ones, at low CRFs, and it waits for each batch
([validation](validation.md#adaptive-probing)).

### Faster probes at another preset

`--probe-preset` encodes the probes at another preset than the rungs
(`--preset`), a faster one, the two-step convex hull of Meta's AV1
pipeline (Wu, Kondratenko, Katsavounidis, SPIE 2020). Two things carry
over differently from a fast preset to a slow one:

- the **shape of the envelope** (which resolution wins at which bitrate)
  carries over well: rungs planned on x264 ultrafast probes landed on the
  resolutions of the exhaustive optimum of x264 fast;
- the **CRF scale** does not: at equal CRF, x264 veryfast scores 2–9 VMAF
  below fast on the drama, x264 ultrafast about the same, SVT-AV1 preset 10
  2–5 below preset 8.

So the rungs are planned on the fast probes, then the **top and bottom
rungs are encoded at `--preset`** (the anchors). At each anchor's quality,
the ratio between the two presets' bitrates and the difference of their
CRFs move the probes: a constant bitrate saving along a curve, like a
BD-rate, and a CRF offset, interpolated in log height between the anchors.
The rungs are planned again on the moved probes and verified at `--preset`
as always; calibration corrects what the anchors did not. In replays of
five preset pairs on two titles, one anchor per rung resolution and two
interpolated anchors missed by about as much (0.5–0.9 VMAF on average for
the pairs worth using, see [validation](validation.md#probes-at-a-faster-preset---probe-preset));
two cost fewer slow encodes.

It only pays when `--preset` encodes **several times slower** than the
probe preset: the anchors are two encodes at `--preset`, and a probe's
measurement costs the same at either preset. Drama, 1 min, M2 Max:

| `--preset` | `--probe-preset` | Without | With | Rungs |
|---|---|---|---|---|
| SVT-AV1 4 | 8 | 5 min 21 s | 4 min 03 s (−24%) | same resolutions and bitrates (±1%), none calibrated |
| x264 fast | ultrafast | 2 min 09 s | 2 min 01 s (−7%) | vs exhaustive optimum: −0.23 VMAF, −1.8% bitrate (without: −0.03, −0.7%) |
| x264 slow | fast | 3 min 01 s | 3 min 17 s | slower: slow is only ~1.5× fast here |
| x265 medium | veryfast | 8 min 06 s | 8 min 40 s | slower: veryfast probes are barely cheaper on ARM |
| SVT-AV1 8 | 10 | 2 min 19 s | 2 min 52 s | slower |

The x264 fast, x264 slow and SVT-AV1 8 runs anchored every rung resolution
(3–4 anchors), before the two anchors of today; with two, they would save
one or two encodes at `--preset`, not enough to change their verdicts.

Pairs to avoid: x265 ultrafast, whose tools differ too much from the other
x265 presets (0.9–2.2 VMAF off after anchoring in replays), and another
codec's probes (H.264 probes for an HEVC ladder: 1.8–6.5 VMAF off on the
cartoon), which is not offered.

### Probes completed by a model

`--ladder-model model.json` (which implies `--probing model`) measures a
few encodes of the digest and lets a **model trained on other titles**
predict the others. (To build one, follow the [step-by-step
guide](model.md); this section is how it works.)

![Three grids of resolutions by CRFs: fixed probing measures 15 to 30 points, a model with 4 anchors measures 4, instant measures none and scores two very fast 360p encodes](assets/model/grid.svg) The rate-quality curves of one encoder are much alike
from a title to the next: once a title is placed by a handful of measured
encodes (the *anchors*), the bitrate and the VMAF of every other
resolution and CRF follow closely.

```mermaid
flowchart LR
    titles[(titles)] --> corpus["qc model corpus<br/>excerpt of each title, 2 s segments,<br/>5 resolutions × 11 CRFs, every frame scored"]
    corpus --> train["qc model train<br/>one linear model per grid point<br/>validated on titles left out"]
    train --> model[(model.json)]
    model --> probe["qc ladder --ladder-model<br/>4–10 anchors measured,<br/>the grid predicted"]
    probe --> rest["level, rung selection,<br/>verification: unchanged"]
```

- **Corpus** (`qc model corpus <source>... --to corpus.jsonl`): an excerpt
  of each title (60 segments of 2 s by default, taken evenly across it) is
  encoded as probes are, at every resolution and at CRFs half a probe step
  apart (x264: 13 to 48; SVT-AV1: 16 to 58, then 63, its highest), and **every frame is scored**: each segment gets
  its bitrate and VMAF at every point of the grid. A title costs 55
  encodes with exact scoring (about 40 minutes for two minutes of 1080p
  with x264 on an M2 Max). The excerpt is also **described**: its
  [features](#from-the-analysis-alone---instant), a few seconds more. The
  file is appended to as measurements come: a run resumes, and titles or
  codecs are added later. A folder stands for every video under it.
  ![Two 3D surfaces over the grid of 5 resolutions by 11 CRFs, coloured by VMAF: the VMAF and the bitrate of a corpus of 30 titles at every point, with the lowest and highest title](assets/model/surface.svg)
- **Model** (`qc model train corpus.jsonl... --to model.json`): for every
  point of the grid, two ridge regressions, of the logarithm of the
  bitrate per pixel and of the VMAF (on a logistic scale, so that a
  prediction never passes 100), on the same two values measured at the
  anchors. They are fitted on segments, the smallest clips the corpus
  knows, and hold for digests made of them. A model is for **one codec and
  preset, and sources of one height** (encodes are scored at the source's
  resolution).
- **Designs**: a model holds several sets of anchors, from ten encodes
  (two per resolution) down to one, and to none with the features of the
  title ([`--instant`](#from-the-analysis-alone---instant)). One anchor per resolution alternates
  between two CRFs from a resolution to the next: a title differs from
  another by the level of its curves *and* by how fast they fall with the
  CRF, and anchors all at one CRF say nothing of the second (on the title
  hardest to predict, five alternating anchors halved the error of five
  anchors at one CRF). The top resolutions get a second anchor at a far
  CRF: content that compresses well keeps 1080p down to its lowest rungs.
- **Validation**: each title of the corpus is left out in turn, predicted
  by a model trained on the others, on 40 digests of 20 segments drawn
  from it. `qc model train` prints, for each design, the mean and the
  worst VMAF error and the mean bitrate error over the qualities a ladder
  uses (VMAF 30 to 98); they are stored in the model. A ladder build takes
  the design with the **fewest anchors whose mean error is within
  `--tolerance`** (0.5 VMAF by default), or the best validated design when
  none is.
- **In the build**: the anchors are measured like any probe; the predicted
  points become probes marked `predicted` in the JSON, their half-width
  being the 95th percentile of the design's validation error at that
  point. Everything after is unchanged: the [level](#quality-level-of-the-probes)
  of the probes is corrected, the rungs are placed on the envelope, and
  **every rung is still verified by a real encode** and calibrated when it
  misses. A resolution a rung needs below the grid still gets a measured
  [challenger probe](#2-probe-encodes), except in an
  [instant ladder](#from-the-analysis-alone---instant), which measures
  nothing.
- **When the model does not apply** (another codec or preset, a source of
  another height, other `--heights`, 10-bit encodes, HDR, film grain
  synthesis), the build probes as `fixed` does and the report says why
  (`probing.model.fallback`).

A reality-TV title of 59 minutes, with a model trained on two other titles
(a drama and a cartoon: it had never seen that one), x264 fast, M2 Max:

| | Probes encoded | Probing | Whole build | Rungs |
|---|---|---|---|---|
| `--probing fixed` | 30 (15 + 15 challengers) | 3 min 36 s | 7 min 16 s | the reference |
| `--ladder-model` (10 anchors) | 10 | 52 s | 3 min 28 s | same resolutions; verification within 1.2 VMAF of the predictions, none calibrated |
| `--ladder-model --tolerance 0.8` (6 anchors) | 6 | 37 s | 3 min 02 s | same resolutions but the last rung; within 0.4 VMAF, none calibrated |
| `--ladder-model --tolerance 1` (4 anchors) | 4 | 25 s | 2 min 47 s | the second rung at 720p instead of 1080p; within 1.0 VMAF, none calibrated |
| `--probing fixed --digest uniform --no-verify` | 27 | 2 min 31 s | 2 min 57 s | not verified |
| `--ladder-model --tolerance 1 --digest uniform --no-verify` | 4 | 27 s | 52 s | not verified; the same resolutions as the line above on the seven top rungs, bitrates within 5% |

How many anchors a tolerance asks for is what the validation of the model
says, and a model of two titles validates each on the other alone: here
ten anchors for the default 0.5 (0.40), six for 0.8, four for 1.

#### From the analysis alone: `--instant`

`qc ladder source --ladder-model model.json --instant` encodes **no probe
and verifies nothing**: the digest is cut (evenly: `--digest uniform`, so
that the title is not analysed first), described, and the model predicts
every curve from that description. About 4 s for titles of 10 minutes to
1 hour on an M2 Max (1.6 s cutting the digest, 2.4 s describing it), 5 s
for a title of a minute, whose segments are too close to each other to be
cut from keyframes.

An instant ladder reads a digest of **20 s**, ten segments, where the
other ladders read 40 s: what an hour-long title allows in five seconds.
`--digest-duration 40` gives the twenty segments back, in 7.5 s. What it
changes, on four whole titles predicted from that many of their segments
(the error of the model and that of the digest together, against the
encodes of 30 to 90 of their segments):

| Segments | VMAF error, mean | Bitrate error, mean | Top rung at VMAF 93 |
|---|---|---|---|
| 5 | 1.40 | 14.8% | 16% |
| 10 (`--instant`) | 1.13 | 9.8% | 13% |
| 15 | 1.01 | 8.4% | 11% |
| 20 | 1.00 | 8.8% | 11% |
| 10, without the encodes (`--no-encode`) | 2.64 | 11.0% | 40% |

The description is the **features** of the digest (package
`ladder/features`), which `qc model corpus` also stores for every segment
of a corpus:

| Source | Features (per 2 s segment) |
|---|---|
| Frame analysis | spatial and temporal information (ITU-T P.910) and their logarithms, mean luma, camera motion (speed of pan, tilt and zoom, shake) |
| The source's own encode | the mean **quantiser** of its frames, read while the digest is cut (8-bit H.264 sources): what its encoder had to do to hold its bitrate |
| x264 ultrafast at 360p, CRF 23 and 35 | bits, residual bits and motion-vector bits per pixel and second (logarithms), PSNR, shares of skipped and intra macroblocks |
| The same two encodes, scored | their **VMAF** against the video, as a viewer of its resolution gets it: four frames spread evenly in each segment in a ladder build, every frame in a corpus |

The quantiser of the source means what it meant in the corpus: it tells
titles apart when the sources are encoded alike (one house mezzanine
format), not across sources of different bitrates.

The third line is what makes the difference. The others tell what an
encoder makes of the video; that one tells what **VMAF** makes of it, on
two encodes that cost under a second: a micro-anchor. Without it the
design below erred by 3.6 VMAF on a title it had not seen; with it, 1.2.

![Mean VMAF error on a title never seen, by design: 3.62 without the scored encodes, 1.16 instant, 1.02 with one anchor, 0.48 with four, 0.31 with ten](assets/model/designs.svg)

The model predicts **every segment** of the digest from its own features,
then averages the bitrates and the scores it predicted: the bitrate of a
digest is the mean of those of its segments. Predicting from the mean
features of the digest gives instead the geometric mean of those bitrates,
under the real one by as much as the segments differ: 13% on average on 39
real titles, 0.6% segment by segment
([validation](validation.md#probes-completed-by-a-model-qc-model)).

**Without any encode: `--no-encode`.** With `--instant --no-encode` (or
`--probing predicted --no-encode`) the two fast encodes and their scores
are left out too: the model reads the frame analysis and the quantiser of
the source. The description then takes 0.5 s instead of 2.4 (a ladder in
about 2 s), and the prediction about twice its error: on 40 titles, each predicted by a
model of the others, 2.18 VMAF and 9.3% of the bitrate against 1.20 and
6.4%. The bitrate holds, thanks to the quantiser of the source (12.2%
without it); the quality does not, because nothing but an encode scored
against the source tells what VMAF makes of a title. No published method
does better without an encode (2.4 to 3.3 VMAF,
[validation](validation.md#probes-completed-by-a-model-qc-model)): use it
to sort or pre-size, not to publish.

An instant ladder measures no challenger probe either: where its rungs
need CRFs past the grid of its model, they are placed on what the model
knows, at lower resolutions. A model of AV1 measured by an earlier
version stops at CRF 58, and the low rungs of a title that compresses
well, which belong at 1080p and CRF 60 to 62, came out at 540p and 360p;
the grid of AV1 now ends on CRF 63 (`qc model corpus` adds that point to
a corpus, then train again).

A build asked not to encode never falls back on probes: with a model
that has no design for it (one trained by an earlier version), it stops
and says so.

The digest of an instant ladder is cut **from keyframes**, every segment
by a process of its own: each starts at the keyframe of the source at or
before its place, so that nothing is decoded but what is kept (a
mezzanine with GOPs of up to 7 s otherwise decodes 1.65 s before each 2 s
kept, on average). Segments closer than 20 s to each other (short titles)
are cut where they are.

A model whose corpus holds the features gets designs without anchor, one
for each thing a build can read of a title: everything (what `--instant`
uses), everything but the quantiser of the source (a source whose decoder
does not tell it), and the same two without the encodes (`--no-encode`);
and one anchor plus the features. They are validated like the others, and `--probing model`
takes the design without anchor by itself the day its validation is
within `--tolerance`. `--probing predicted` is `--instant` without its
other choices: the digest of `--digest`, and every rung verified unless
`--no-verify`.

**What it is worth depends on the corpus.** With the three titles at
hand, each predicted by a model of the two others, then verified by the
engine to see what the prediction was worth:

| Title | `--instant` | Rungs right as predicted | The others |
|---|---|---|---|
| Cartoon, 10 min 36 s | 4 s | 4 of 6 (measured VMAF within 1.3 of the prediction) | one CRF step off |
| Drama, 1 min | 10 s | 5 of 8 (within 1.4) | one CRF step off |
| Reality show, 59 min | 4 s | 2 of 8, the two top rungs (within 1.2) | CRFs 1.5 to 2 too high |

![Five small charts, one per resolution, of VMAF against bitrate for a cartoon the model had never seen: the predicted curve follows the measured encodes within about one VMAF point](assets/model/curves.svg)

On the rungs left as predicted, announced bitrates are 0 to 18% under the
measured ones on the cartoon, 2 to 8% over on the drama, and 12% under
then 2% over on the reality show: the bitrate is the weaker half of the
prediction (8% on average in validation), and a rung to be declared in a
manifest deserves its verification. A corpus must also hold content like
the video: segments calmer or busier than any it was trained on are
predicted by extending straight lines, where errors are largest. *Right* means what it means for
any rung: within 1.5 VMAF of its prediction once encoded, 0.5 for the top
one.

So an instant ladder is, today, right on titles that resemble what the
model saw and 2 to 3 VMAF off on the one that does not: the reported
error (`probing.model.meanVmafError`, printed with the ladder) is what
tells them apart on average, not title by title. Two ways to make it
safe: `--probing predicted`, which keeps the verification and corrects
the rungs that miss (1 min 09 s to 2 min 09 s on these titles, against 2 min 50 s
to 7 min 16 s with fixed probing), and a larger corpus
([validation](validation.md#probes-completed-by-a-model-qc-model)).

### Quality level of the probes

Every probe and rung is scored on the **same sampled frames** of the digest
(common random numbers): their differences are precise, but they share the
error of those frames. Frames harder than the digest's average put every
measurement below its exact value by the same amount. On a 59-minute
reality-TV title, the default sample read 0.67, 0.84 and 0.91 VMAF below the
exact value on three very different encodes (x264 1080p, SVT-AV1 1080p, x264
720p). At the top of a rate-quality curve, which is flat, one VMAF point is
25–30% of bitrate: the AV1 ladder aimed at VMAF 94 on that shifted scale, and
its top rung delivered 94.9 at 5.96 Mb/s where 94.1 needed 4.58 Mb/s.

So after probing, the top rung planned on the probes is encoded once at the
rungs' preset and scored **both like a probe and on every frame**: the
difference (`probing.level.offset` in the JSON) moves every probe, and every
sampled rung measurement, onto the exact scale. The top rung is then
verified on every frame and corrected until it lands within 0.5 of its
target (a second secant step, between its own two measurements, when the
first falls short). On that title, at `--top-vmaf 94`:

| Top rung | Before | After |
|---|---|---|
| AV1 (SVT preset 8) | CRF 30, 5.00 Mb/s, ≈ 94.6 exact (93.6 as sampled) | CRF 31, 4.23 Mb/s, 93.83 exact |
| H.264 (x264 fast) | CRF 24.5, 5.48 Mb/s, 92.9 as sampled | CRF 24, 5.43 Mb/s, 93.86 exact |

The offsets measured were +0.99 (AV1) and +0.69 (H.264). The AV1 ladder,
which came out above the H.264 one at their measured qualities, is 22%
lighter at the top: the exact curves of the title put AV1 20% below H.264 at
VMAF 94. It costs one encode and an exact scoring of the digest (about 25 s
with a 1080p digest), plus an exact scoring of the top rung and, when the
top rung needs one, a correction encode: 10–30% more time on that title.

## 3. Rate-quality curves

For each resolution, the probes give points (bitrate, VMAF, CRF). The curve
is a **monotone cubic in log(bitrate)** through them (PCHIP, Fritsch and
Butland's slopes):

- It bends with the probes and never overshoots them. Straight lines, which
  qc used until then, run under a concave curve: read at 399 encodes lying
  between the default probes of 40 titles, they were **0.83 VMAF too low**
  on average with x264, in the same direction every time, and 0.29 with
  SVT-AV1. The cubic is within 0.15 and 0.10, without a bias worth
  correcting and without one more encode
  ([validation](validation.md#curves-between-the-probes-corpusval)).
- VMAF is made **non-decreasing** by isotonic regression (pool adjacent
  violators): close probes can be inverted by measurement noise, and a
  non-monotone curve would break the rung search.
- VMAF is **never extrapolated** beyond the probed bitrates: the envelope
  only trusts measurements.
- The CRF, on the other hand, **is** extrapolated linearly: log(bitrate) is
  close to linear in CRF, which is what lets a rung ask for a bitrate between
  or beyond the probes.

## 4. Envelope

The envelope samples 200 log-spaced bitrates between the lowest and the
highest probe. At each one it keeps the resolution whose curve gives the
highest VMAF. Low bitrates favour low resolutions and high bitrates favour high
ones. The crossover points depend on the content, and capturing them is most of
the value of per-title encoding.

## 5. Rung selection

Defaults (all configurable, see [CLI](cli.md)):

| Constraint | Default | Rationale |
|---|---|---|
| Top VMAF | 95 | Above ~93–95 viewers see no difference while bitrate keeps growing |
| Step | 6 VMAF | A clearly visible step. Often quoted as "one JND", which has no primary source: on VideoSet the just-noticeable step averages 6.9 VMAF with a standard deviation of 3.3, and its authors conclude there is "no simple rule of thumb" ([Amirpour et al., QoMEX 2022](https://athena.itec.aau.at/wp-content/uploads/sites/12/2022/07/QoMEX_22__VMAF_JND_Poster.pdf)); differences of 2 or less are generally invisible |
| Bitrate ratio between rungs | 1.5–2.5 | Keeps ABR switches meaningful without holes |
| Minimum VMAF | 30 | Below this a rung is not worth serving |
| Minimum bitrate | 145 kb/s | Apple's lowest rung |
| Maximum rungs | 8 | |
| Maximum bitrate | none | Device or delivery cap |

Algorithm:

1. **Top rung**: the cheapest envelope point reaching the top VMAF (or the best
   point when the title never reaches it), capped by the maximum bitrate.
2. **Next rungs**: from the previous rung (bitrate B, quality V), target
   quality V − step. Its bitrate is the lowest envelope bitrate reaching it,
   interpolated in log scale, then clamped to [B / 2.5, B / 1.5].
3. Stop at the minimum bitrate, the minimum quality or the maximum number of
   rungs.
4. **Resolutions never increase** as bitrate decreases. A rung takes the
   highest resolution not above its predecessor whose curve covers its bitrate.

### Imposed shapes

The automatic shape is the default. `--rungs` imposes one instead:

| `--rungs` | Rungs | Resolutions | Bitrate of each rung |
|---|---|---|---|
| `auto` (default) | as many as the steps allow | best of the envelope | one step (6 VMAF) below the previous rung, ratio 1.5–2.5 |
| `5` | exactly 5 | best of the envelope, never increasing | envelope bitrate reaching the rung's quality target |
| `1080,720,720,540,360` | one per entry, highest first | as listed (a height may repeat) | bitrate at which **that resolution's** curve reaches the target |

In both imposed shapes the **quality targets are evenly spaced** from the top
(`--top-vmaf`, or the best the title reaches) down to the title's natural
bottom: the envelope quality at `--min-bitrate`, but not below `--min-vmaf`. With
imposed resolutions only those resolutions are probed, which saves encodes, and
a rung whose target lies more than 2 VMAF outside its resolution's probed range
is flagged as *extrapolated* (its verification encode then matters most).
Resolutions above the source, or a count that contradicts the listed
resolutions, are rejected before any encode.

Example on the 1-minute drama (H.264), every rung verified:

```
qc ladder source.mov --rungs 1080,720,540,360 --top-vmaf 93
  1080p  4.44 Mb/s  CRF 24    predicted 93.0  measured 93.4
   720p   909 kb/s  CRF 31    predicted 76.0  measured 77.2
   540p   418 kb/s  CRF 34    predicted 59.0  measured 58.7
   360p   223 kb/s  CRF 34    predicted 42.1  measured 41.6
```

## 6. Settings

- **CRF**: read on the rung resolution's curve at the rung bitrate, rounded to
  the encoder granularity (0.5 for x264/x265, integer for SVT-AV1) and clamped
  to the codec range.
- **Capped CRF (VBV)**: `maxrate = 2 × bitrate` over a 2 s buffer
  (`bufsize = 4 × bitrate`), the HLS peak limit for VOD. A 1.5× cap was tried
  first: it cost up to 4 VMAF points on a cartoon with a very bursty bitrate.
- **10-bit**: `--encode-bit-depth 10` encodes in `yuv420p10le` (Main10). It
  is usually more efficient for HEVC and AV1, even from 8-bit sources. HDR
  sources are always encoded in 10 bits ([section 10](#10-hdr-sources)).
- Every rung comes with a copy-pasteable ffmpeg command for the whole title,
  writing to a numbered file (`01-1080p.mp4`, `02-720p.mp4`…) so rungs sharing
  a resolution do not overwrite each other.

## 7. Verification and calibration

Each rung is encoded on the digest **with its final settings, VBV included**,
and measured. The report shows predicted and measured VMAF and bitrate side by
side. The **top rung is scored on every frame** of the digest: it is the
quality the ladder promises (`--top-vmaf`), and its most expensive rung.

When a rung misses its prediction by more than 1.5 VMAF (0.5 for the top
rung), its CRF is corrected
by **one secant step**. The step uses the slope dVMAF/dCRF between the two
probes of its resolution that surround its CRF, and the rung is then
re-encoded and re-measured. The measured bitrate of a corrected rung replaces
the planned one, as the better estimate for the manifest's `BANDWIDTH`.

### Rung quality

The verification encodes are the renditions viewers will get, so they are
measured with more than VMAF: the metrics and viewing devices of `--metrics`
and `--devices` (by default XPSNR, CAMBI and PSNR, about 5% more CPU), on the
same sampled frames. Probes stay VMAF-only: they only shape the curves. The
report adds a *Rung quality* table and two checks:

- **Banding-limited rungs**: a rung with visible banding (CAMBI above 5) on
  at least 5% of its scored frames; isolated frames (a dark fade, a sky) do
  not count. More bitrate at the same bit depth fixes banding poorly; a 10-bit
  encode (`--encode-bit-depth 10`) fixes it better. Unless the banding is
  the **source's**: when at least half of the banded frames are banded in
  the source too (CAMBI on the digest at those frames), the finding says so,
  and that only debanding the source removes it.
- **VMAF and another metric disagreeing**: VMAF scores a rung at least 2
  points above another while XPSNR scores it at least 0.5 dB below, or
  SSIMULACRA2 (`--metrics xpsnr,cambi,ssimulacra2`) at least 2 points below,
  beyond the sampling noise of either. It usually points at a resolution trade-off VMAF rewards
  more than pixel fidelity (upscaled low resolutions, sharpening) and is
  worth a look before trusting the ladder's order.

With `--devices phone,4k` each rung also gets the VMAF of those viewing
conditions: a rung that looks mediocre on a TV can be plenty for a phone.

### Codecs compared

A run with several codecs (`qc run --codecs h264,av1`) compares its ladders
**at equal quality**: every newer codec against the oldest one, on the
qualities both ladders reach, read on their verified rungs (the logarithm of
the bitrate interpolated in VMAF between two rungs). The report gives the
gap at the highest quality both reach and on average, e.g. "av1 needs 33%
less bitrate than h264 at VMAF 92.9 (44% less on average from VMAF 61)".
Top rungs are not compared as they stand: each is within 0.5 VMAF of the
target, so two of them can be 0.6 VMAF, or 5% of bitrate, apart. Reading
between rungs has an error of its own, measured against dense grids: under
1 point on the average gap, up to 2.6 at the top quality, which the 3%
tolerance below covers; a cubic interpolation does no better
([validation](validation.md#reading-between-the-rungs)).

A newer codec costing over 3% more is a **warning**. It is not a
measurement error, and it has causes worth knowing: a digest of scenes the
newer encoder handles no better (`--digest top`), a preset too fast for it,
or the model: VMAF v1 counts chroma, where SVT-AV1 gives less than x264.
On the most complex scenes of a reality-TV title, AV1 came out 7% costlier
than H.264 at VMAF 93 by v1, and ahead of it by v0.6.1; on a balanced
digest of the same title, 33% lighter
([validation](validation.md#codecs-at-equal-quality-when-av1-costs-more-than-h264)).
Library: `ladder.CompareRates`.

## 8. Per-shot rungs

`--per-shot` adds to every rung a per-shot version with the same pooled
(frame-weighted mean) VMAF: one CRF per shot, allocated at equal
rate-quality slope, a lighter version of Netflix's Dynamic Optimizer.

```mermaid
flowchart LR
    shots["shots<br/>scene cuts of the source,<br/>moved to the GOP grid"] --> probes
    probes["2 exact chunked probes of the digest<br/>per rung resolution<br/>(rung CRFs ± 30% of the probe span)"] --> models
    models["model per digest piece:<br/>ln R and VMAF parabolas in CRF,<br/>bent as the title's curves"] --> predict["models of the other shots:<br/>ridge regression on the SI<br/>and TI of the shot"]
    models --> lambda["λ by bisection on the digest:<br/>pooled VMAF = the rung's, as modelled"]
    predict --> title["same λ on every shot of the title"]
    lambda --> title
    title --> verify["verification: digest encoded<br/>chunk by chunk"]
```

- **Shots** come from the scene detection of the [analysis](analysis.md)
  (one decode of the title). `qc run` reuses the analysis it already made of
  the source; a standalone `qc ladder` analyses the source alongside the
  digest and the probes, so the decode overlaps them instead of following
  them. Each cut moves to the nearest boundary of the fixed 2 s GOP grid, so
  every rung keeps aligned keyframes, as ABR segmenting requires; cuts closer
  than a GOP merge.
- **Per-shot probes**: for each rung resolution, the digest is encoded at two
  CRFs bracketing that resolution's rungs, chunk by chunk as the per-shot
  rungs will be (a chunk restarts rate control and lookahead: ~3% bitrate at
  equal CRF), and **every frame** is scored.
  Every digest piece (the part of a shot inside a digest segment) gets its
  bitrate and VMAF at both CRFs. Between and around them, its log bitrate
  and its VMAF are each a parabola in CRF through both measurements, bent
  as the title's own curves are at that resolution (the curvature of the
  per-title probes nearest to those CRFs): a shot has its level and its
  slope, and the title's curvature. A first model, VMAF quadratic in log
  bitrate, promised the shots of the top rungs up to 6 VMAF and 25% of
  bitrate more than they delivered
  ([validation](validation.md#long-titles-pieces-features-and-the-verification-guard)).
- **A digest on the GOP grid**: with `--per-shot`, every segment of the
  digest starts where a GOP of the title does. Shots being runs of whole
  GOPs, a segment is then one GOP of one shot, encoded as the title encodes
  it. A segment starting anywhere straddles shots and GOPs: its pieces
  start with a keyframe the title has not there and stop short of a GOP,
  and the shot they stand for inherits a model that is not its own. In
  replays of the allocation on a title encoded whole, this alone turned a
  loss of 1% into a gain of 0.5%
  ([validation](validation.md#long-titles-pieces-features-and-the-verification-guard)).
- **Shots outside the digest** (most of a long title) get a model predicted
  from the logarithms of their mean spatial and temporal information, by a
  ridge regression on standardised features, fitted on the measured shots.
  The source's own bitrate, used at first, says nothing of the shots of a
  near-constant-bitrate mezzanine.
- **Allocation**: for a slope λ, each shot takes the CRF maximising
  VMAF − λ·bitrate; at the optimum every shot has the same dVMAF/dbitrate.
  Equal slope in **bitrate**, not in log bitrate, is what maximises the pooled
  VMAF at a given total size: equal dVMAF/dlog(R) would favour shots that are
  already expensive. λ is found by bisection so that the digest's pooled VMAF
  equals the per-title rung's **as the same models see it** (every shot at the
  rung's CRF): the models' own biases (no rate cap, every frame scored) then
  cancel, where aiming at the rung's measured VMAF left per-shot rungs ~1 VMAF
  short. The same λ is then applied to every shot of the title. CRFs stay within the probes' range ± half the
  spread, where the models are trusted.
- **Mechanism**: x264 and x265 accept zones through their private parameters,
  but SVT-AV1 has no per-frame quantiser control reachable from ffmpeg. The
  one mechanism working for all three is **chunked encoding**: each shot (a
  run of whole GOPs) is encoded separately, starting with its keyframe, and
  the chunks are joined without re-encoding (`-f concat -c copy`). Decoding
  the joined file gives exactly the frames of the separate chunks for x264,
  x265 and SVT-AV1 (checked by frame checksums). Adjacent shots sharing a CRF
  are merged. The chunks of one encode are independent, and encode four at
  a time: a chunk is too short for an encoder to keep every core busy, and
  ffmpeg's start-up is a good part of it. Each chunk decodes its source from 2 s before its first frame
  and drops the frames before it (`trim` in its filter chain): seeking straight to the
  chunk lands on the source keyframe before it, which in a long-GOP source
  need not be a clean random access point, and the H.264 decoder then drops
  frames whose references it lacks (see
  [validation](validation.md#per-shot-rungs-ladderval--per-shot--shot-optimum)). The
  chunks of the title (the rung's command) are seeked from the video's first
  frame with absolute seeks, like the digest's segments, so a video starting
  after its audio or a container starting before 0 gets every frame once.
  Each chunk's timestamps then restart at its first frame
  (`setpts=PTS-STARTPTS`): counted from the trim point, half a frame
  earlier, frames whose container times are rounded (Matroska's
  milliseconds at 60, 59.94, 29.97 or 23.976 fps) fall on either side of
  the encoder's half ticks, and one rounded up would leave a hole of a frame
  at the join. The joined rung is constant frame rate at the source's rate.
  The command of a per-shot rung is a short shell script.
- **Verification**: the digest is encoded chunk by chunk with the pieces'
  CRFs and the rung's VBV cap, and measured, two rungs at a time like the
  per-title verification. The gain reported is the bitrate
  saved against the per-title rung **at equal VMAF**, the VMAF difference
  between the two converted to bitrate by the local slope of the rung's curve.

### The per-shot ladder

Per-shot rungs are, read the other way, **a ladder for each shot**: the
reports show the whole shots × rungs allocation, and `ladder.Result` keeps
it (`Shots`, and per rung `PerShot.Shots`, in the same order).

- For each shot: its time range, whether its model was **measured** on the
  digest or **predicted** from similar shots, its complexity (the source's
  bitrate over the shot, a proxy of spatio-temporal complexity as the
  mezzanine encoder saw it, and the mean temporal information TI) and its
  **cost**, its predicted bitrate over its rung's average, averaged over the
  rungs.
- For each shot and rung: the CRF, the predicted bitrate and VMAF (the shot
  model at that CRF, without the rung's rate cap) and, for shots in the
  digest of a verified rung, the bitrate and VMAF of the shot's part of the
  verification encode (`measured`; its VMAF comes from the sampled frames
  falling in the shot, `scoredFrames`).
- **Terminal**: a table of every shot (up to 16; longer titles list the 8
  most and 8 least expensive, in time order, with the skipped shots
  counted), one cell per rung with the CRF, the predicted bitrate and, when
  the terminal is wide enough, the predicted VMAF.
- **HTML**: a chart of every rung's per-shot bitrate along the title, as
  steps on a log scale: a vertical slice is the shot's own ladder. It shares
  the zoom of the other time charts; its tooltips give the shot's exact time
  range and, per rung, the bitrate, CRF, predicted VMAF and measurement. The
  sortable table below lists every shot; sorting a rung's column by bitrate
  ranks the shots by cost, and a shot's start time zooms the chart on it.

**Rejected versions.** A per-shot version whose verification costs more
than its rung at equal VMAF is dropped (`Rung.PerShotRejected` keeps what
was tried, and the report says so): a measurement on the digest outweighs
the models that placed it. It happens where quality saturates, at the top
of the ladder, where the shot models are least exact.

Per-shot rungs cost two exact measurements per rung resolution plus one
verification per rung, on top of the per-title ladder. They are opt-in: on
short titles they saved 0–4% at equal VMAF (60–100% of the exhaustive
per-shot optimum, itself only 0.5–5.5% on this corpus); on a long title,
where most shots are predicted rather than measured, they saved 0.6–1.9%
on the five rungs delivered (1.3% on average; the top rung's version was
rejected), where they lost about 1% before the digest followed the GOP grid
(see
[validation](validation.md#per-shot-rungs-ladderval--per-shot--shot-optimum)).

### Per-shot resolution (experimental)

`--per-shot-resolution` (library: `Options.PerShotResolution`, which implies
`PerShot`) lets each shot of a per-shot rung pick its **resolution** as well
as its CRF: the per-shot convex hull over (resolution, CRF) of Netflix's
Dynamic Optimizer, at equal slope λ and under the same pooled-quality target
as per-shot CRF. `--per-shot` alone is unchanged.

- **Resolutions**: a shot of a rung may take the rung's resolution or the
  rung resolutions just above and below it (only resolutions the ladder
  already probed). Static, detailed shots tend to go up, busy ones down.
- **Models**: the per-shot probes of every rung resolution are widened to
  the qualities of the neighbouring resolutions' rungs, read on the
  resolution's per-title curve: its CRF range grows, and when it spans more
  than three spreads (~12 x264 CRF) extra probes go inside it. Every
  segment between two adjacent probes gets its own models, exact through
  both, and offers its CRFs to the allocation: models stay local. (A first
  version fitted one model per shot through all the probes by least
  squares; on the drama excerpt it predicted the top per-shot rung 1.9 VMAF
  above its verification.)
  VMAF is always computed at the model resolution after bicubic upscaling,
  so shots at different resolutions compare on one scale.
- **Cost**: the extra probes are reported (`Result.ShotProbing`: probes and
  `extra`). On the 24 s drama excerpt with 4 rung resolutions: 14 exact
  chunked probes of the digest instead of 8 (+6), one verification per
  rung as before.
- **Encoding**: chunks carry their resolution (`encode.Chunk.Width/Height`)
  and are joined into one file per rendition. x264 and SVT-AV1 repeat
  their parameter sets (SPS/PPS, sequence header) at every keyframe, so the
  MP4 concat of chunks at several resolutions decodes exactly (every frame
  identical to the chunks decoded alone). x265 in MP4 keeps them only in the
  first chunk's `hvcC`, and the later chunks decode as garbage: HEVC
  renditions changing resolution are joined through MPEG-TS
  (`hevc_mp4toannexb` writes VPS/SPS/PPS at every keyframe) and remuxed to
  MP4 as `hev1`. The per-shot commands do the same.
- **Measurement**: the reference and the distorted stream are decoded at
  the model resolution; a stream changing resolution keeps its ffmpeg filter
  graph (`-reinit_filter 0`), whose scale reconfigures itself for the new
  size. A rebuilt graph would restart the frame counter of the sampling
  `select` and score the wrong frames. Frames are bit-exact with each chunk
  decoded and upscaled alone.
- **Manifest**: a rendition declares its largest resolution
  (`PerShot.Width/Height`, the HLS `RESOLUTION` / DASH `width`/`height`),
  and its bitrate as usual. Its `CODECS` level must cover that resolution.
- **Player caveat**: resolution then changes inside a rendition, at shot
  boundaries (always keyframes). ffmpeg decodes it cleanly (checked above);
  players are not tested here. Many players cope with resolution changes
  at keyframes (they happen on every ABR switch), but hardware decoders and
  some TV and set-top players may not reinitialise mid-rendition, and an
  `avc1`/`hvc1` sample entry with a different in-band SPS is not strictly
  conformant (`avc3`/`hev1`, or one sample entry per resolution, is). Apple requires `hvc1` for HEVC, which
  excludes in-band parameter sets: HEVC per-shot resolution does not suit
  Apple devices. Test the target players before using it.

**Results** (H.264, full title, exact VMAF; see
[validation](validation.md#per-shot-resolution-ladderval--shot-resolutions)):
per-shot resolution saved 2.0% on a drama excerpt and 3.6% on a cartoon
excerpt at equal pooled VMAF (per-shot CRF: 0.8% and 0.1%), but unevenly.
The large gains sit at the ends of the ladder, where the per-title ladder's
resolution was not the best one: the cartoon's 1080p rung moved entirely
to 720p (−15%, level with the exhaustive (resolution, CRF) optimum), and
the 270p rungs moved to 360p (−8 to −12%). Middle rungs gained little or
lost (−11% on the drama's 720p rung, which came out 1.2 VMAF short): the
shot models, fitted on a widened CRF range, predict VMAF about 2 points too
high there, and allocations exploit such errors. It costs 6–8 extra exact
probes (+3–22% build time). It stays **experimental**: most of its gain is
a per-title resolution choice made per shot, and it needs players that
accept resolution changes within a rendition.

## 9. Film grain synthesis (AV1)

`--film-grain auto|off|1-50` (AV1 only; other codecs of a run ignore it)
encodes with SVT-AV1 film grain synthesis (`film-grain=N:film-grain-denoise=1`):
the encoder denoises its input, codes the clean picture and signals grain
parameters the decoder adds back. Grain is what codecs spend the most bits on
for the least perceived quality.

- **Detection**: the noise of the digest's luma is measured on the 20%
  flattest 16×16 blocks of 8 frames with Immerkær's estimator (the
  Laplacian-difference mask cancels smooth content, so what remains there is
  grain), in 8-bit code values. Clean digital sources measured 0.2–0.5; `auto`
  treats 1.0 and above as grainy.
- **Level calibration** (`auto`): SVT-AV1's level is a denoising strength, and
  how much grain the decoder puts back depends on the content (on synthetic
  grain of σ 2.7 and 5.8, level 30 gave back 89% and 52% of it). The digest
  is encoded at levels 10, 25 and 50 (two at a time) and the level whose
  synthesised grain comes closest to the source's is kept.
- **Fidelity against a denoised reference**: VMAF penalises synthesised grain
  for not matching the source's grain sample by sample. Every probe and rung
  is therefore decoded **without its grain** (`-export_side_data film_grain`)
  and scored against a denoised reference: the digest encoded near losslessly
  (CRF 4) with the same level and decoded without grain, i.e. SVT-AV1's own
  denoised picture. The bitrate stays the encoded file's.
- **Grain fidelity check**: each rung, decoded as viewers see it (grain
  applied), has its noise compared with the source's at the rung's
  resolution: the standard deviation (ratio shown in the report, flagged
  beyond ±30%) and the lag-1 autocorrelation of the high-pass residual, a
  two-number signature of the grain's spectrum (a coarse grain is more
  correlated than a fine one).

Film grain cannot be combined with per-shot rungs.

## 10. HDR sources

A PQ or HLG source gets a 10-bit ladder (an 8-bit request, the default
included, is upgraded and reported) whose every probe, rung and rendered
command carries the source's colour description (`setparams` on the frames,
which the encoders turn into VUI or sequence header fields) and, for HDR10,
its mastering display and content light level: x265 `hdr10=1:hdr10-opt=1:
master-display=…:max-cll=…`, SVT-AV1 `mastering-display=…:content-light=…`,
colour tags only for x264 (HDR in H.264 is rarely played, the ladder warns)
and NVENC (which writes the metadata only when ffmpeg forwards it from the
source). The digest keeps the code values, and its measurements know they
score HDR. Rungs are placed by VMAF on the HDR signal (`--hdr-metric pq`) or
on an SDR tone mapping (`tonemap`); verified rungs also get wPSNR and ΔE
ITP. Why, and the checks of the rendered encodes: [hdr.md](hdr.md#5-hdr-ladders).

## 11. Renditions

`--encode-ladder <folder>` encodes the ladder once built: every rung on the
whole title, with the settings of its command (resolution, CRF, rate cap,
preset, GOP, bit depth, HDR signalling, film grain level), into
`<folder>/<codec>/01-1080p.mp4`, `02-720p.mp4`… With `--per-shot`, each rung
also gets its per-shot version (`01-1080p-pershot.mp4`), encoded chunk by
chunk with the CRFs (and resolutions) of its shots and joined without
re-encoding. Two renditions are encoded at once; the dashboard follows the
frames written.

The ladder is planned on the digest; the renditions are the whole title.
Each one is therefore checked against the source (skip with
`--no-rendition-check`): its VMAF at the precision of `--precision`, with
its confidence interval, and its average bitrate. The reports list them next
to the predictions, and two findings flag the gaps:

- **rendition quality**: the checked VMAF is further from the prediction
  than the check's interval plus the calibration tolerance (1.5);
- **rendition bitrate**: the whole-title bitrate is more than 10% off the
  ladder's. Declare the measured bitrate as `BANDWIDTH` in the manifest:
  Apple's HLS authoring rules want it within 10% of the real peak segment
  bitrate.

From the library, `ladder.Engine.Encode` does the same on a built
`Result` (the engine needs `ladder.WithRenditionEncoder`, which
`encode.FFmpeg` implements), and `pipeline.Options.Renditions` adds the
stage to a run. `Result.RungParams` gives the settings a rung is encoded
with, and `Result.Prediction` what the ladder predicted for a rendition.

The renditions are ready to package (`shaka-packager`, `mp4box`, `ffmpeg
-f hls`): every rung shares the GOP, so their keyframes align.

## 12. One ladder for several videos

```sh
qc ladder episode-01.mov episode-02.mov episode-03.mov -c av1
qc ladder episode-01.mov episode-02.mov episode-03.mov -c h264,av1   # one ladder per codec
```

Several sources get **one ladder for all of them**: the episodes of a
programme, the titles of a collection, encoded with the same rungs
(per-program, per-category encoding). The stages are those of a title; what
changes is the digest and how the rungs are read.

- **Each video weighs the same.** The digest takes as many segments in
  every video, whatever its length: the 20 segments of a title are shared
  between them (two videos give 10 each, three 7), and no video gives fewer
  than 4, so six videos make a 48 s digest. `--digest-duration` is the
  length of the whole digest, shared equally. An hour-long episode does not
  outweigh a one-minute trailer.
- **Each video is balanced on its own.** With the default `--digest
  balanced`, the segments of a video are moved until they have *that
  video's* SI and TI; the digest then has the average of the videos'. The
  digest could also be balanced as a whole, which reaches the same average
  with segments that represent no video in particular: on three real
  titles it gave a cartoon segments half as busy as the cartoon and a
  reality show segments 40% busier than the show, and under-read the
  cartoon by 2 VMAF and more than 15% of its bitrate
  ([validation](validation.md#one-ladder-for-several-videos)). `--digest
  top` takes the most complex scenes of each video, `--digest uniform`
  evenly spaced segments, without analysis. Videos shorter than their share
  are taken whole.
- **The videos share their format**: resolution, frame rate, bit depth and
  dynamic range (SDR, or the same HDR transfer). Their frames are
  concatenated as they are, and one set of rungs has one frame rate and one
  top resolution. Anything else is refused before any work, naming the two
  files and what differs.
- **Every verified rung is read video by video.** The verification encode
  of a rung is one encode of the digest; its VMAF and its bitrate are also
  computed on the frames (and packets) of each video (`measured.titles` in
  the JSON, the *Per-video quality* table of the reports). Probes and rungs
  are otherwise selected on the whole digest.

Three findings read these numbers:

- **a video under the program** (warning): on the top rung, a video scores
  more than 2 VMAF below the program. The shared ladder under-serves it; a
  ladder of its own would reach the target;
- **a video above the program** (note): more than 2 VMAF above, it would
  reach the target with fewer bits; otherwise **every video is within N
  VMAF of the program on the top rung**;
- **videos apart down the ladder** (note): below the top rung, the rung
  where the videos differ most, when by more than 6 VMAF (a rung step). One
  CRF for all gives the top rung one quality at different bitrates, and the
  lower rungs different qualities: an animated title holds up at 360p where
  a handheld documentary does not.

`--encode-ladder` encodes **every video** with the ladder, into a folder
each (`<folder>/<codec>/<video name>/01-1080p.mp4`…), and checks each
rendition against its own video. Its prediction is then what the rung
measured on the segments of that video, not over the program.

A program ladder costs what a title's does, plus the frame analysis of every
video (they are analysed one after the other): three videos of 71 minutes
in all took 6 min 08 s, 1 min 16 s of it analysing them. Several codecs
(`-c h264,av1`) share those analyses and the digest, as for one title: the
videos are analysed once, and every codec is measured on the same frames.
Per-shot rungs
are not available (`--per-shot` is refused), `qc run` works on one video,
and the commands printed with `--commands` read the first video: replace its
path to encode the others.

From the library:

```go
res, err := engine.BuildProgram(ctx, []string{"ep1.mov", "ep2.mov", "ep3.mov"}, ladder.Options{Codec: "av1"})

for i, video := range res.Sources {                 // the videos, in order
	top := res.Rungs[0].Measured.Titles[i]          // the top rung on that video
	fmt.Println(video.Info.Path, top.VMAF, top.Bitrate)
}
```

`Result.Source` is the first video, `Result.Digest.Titles` what the digest
took of each (with its SI and TI next to the video's).
`ladder.FormatDifference` is the format check, `pipeline.Options.Program`
the other videos of a run's ladders, and `Engine.PrepareProgram` what the
builds of several codecs share (`Options.Prepared`).

## 13. Energy

Every ladder built with encodes reports what encoding it on the whole title
costs, in the terminal and HTML reports (section *Energy*) and in the JSON
(`energy`, and `encode` on each rung):

- **per rung**, the CPU time of its encode in core-seconds, minutes or
  hours: that of its verification encode of the digest (or, without one,
  the mean of the probes at its resolution, marked *estimated*), scaled to
  the title by the share of the title the digest holds;
- **the decode of the source**, which every encode of the title pays on top
  of encoding (a 25 Mb/s 1080p source costs as much to decode as a 360p
  rung costs to encode). The build decodes up to 8 segments of the digest
  again, each over its first second then whole: the difference leaves out
  the frames a seek decodes before the segment;
- **the total**, and with `--core-watts W` its energy in Wh or kWh at W
  watts per busy core (the CPU time is measured; the watts are yours: about
  5–15 W per core on a server, depending on the CPU).

`--energy-tolerance X` (in VMAF, below `--step`) trades a little quality for
energy: each rung keeps its bitrate but takes the lowest resolution whose
curve is within X VMAF of the best at that bitrate, the rungs staying in
decreasing resolution. Fewer pixels to encode, and to decode on the players.
The report lists the rungs it moved, the VMAF each loses, and the CPU time
saved, estimated in proportion of pixels. On a title of the corpus at
`--energy-tolerance 1`, the 720p rung went to 540p at the same bitrate for
0.6 VMAF less, and about 16% of the ladder's encode CPU.

Measured on a 59 min 1080p reality show (H.264, model probing), against
`/usr/bin/time` on the whole-title encode with each rung's command:

| Rung | Predicted (encode + decode) | Measured | Error |
|---|---|---|---|
| 1080p | 7796 core-s (6717 + 1079) | 7517 core-s | +4% |
| 360p | 1780 core-s (701 + 1079) | 1732 core-s | +3% |

The decode alone measured 1133 core-s on the whole title (1079 predicted).
Instant ladders encode nothing and report no energy.

## Cost and accuracy

| Title | Codec | Wall time (M2 Max) | Check |
|---|---|---|---|
| Drama, 1 min, 1080p | H.264 | ~2 min | vs exhaustive optimum: mean −0.04 VMAF, −0.7% bitrate |
| Cartoon, 10:36, 1080p | H.264 | 1 min 39 s | rungs on the full title: predicted VMAF within 0.86; bitrate ~7% above prediction |
| Drama, 1 min | AV1 (SVT preset 8) | 2 min 12 s | top rung 35% lighter than H.264 |
| Drama, 12 s, 10-bit | AV1 Main10 | 50 s | predictions within 0.4 |
| Drama, 1 min | HEVC (x265 veryfast) | 6 min 04 s | x265 is slow on ARM; try `--preset superfast` |
| Drama, 1 min | H.264, `--probing adaptive` | ~2–3.5 min | 22 encodes instead of 23; vs exhaustive optimum −0.12 VMAF, −1.2% bitrate |
| Drama, 1 min | AV1, `--probing adaptive` | ~5.5 min | 22 encodes; −0.05 VMAF, −0.6% from the optimum (fixed: +1.94, +5.3%) |
| Drama, 30 s | H.264 / AV1, `--per-shot` | +2–4 min | full title: −2.1% / −4.1% bitrate at equal VMAF |
| Drama, 1 min | H.264, `--per-shot` | 5 min 35 s (per-shot stage 3 min 15 s) | before parallel chunks and verifications: 6 min 29 s (4 min 05 s), same allocations |
| Drama, 1 min | AV1 preset 4, `--probe-preset 8` | 4 min 03 s | 5 min 21 s probed at preset 4, same rungs ([details](#faster-probes-at-another-preset)) |
| Cartoon 10:36 + drama 1 min + reality show 59 min, [one ladder](#12-one-ladder-for-several-videos) | H.264 | 6 min 08 s (analysis 1 min 16 s) | top rung on the three whole videos: VMAF 95.3 at 5.25 Mb/s on average for 95.3 at 5.21 on the digest; each video within 1.0 VMAF and 7% of its reading |
| Drama, 12 s + synthetic grain σ 5.8 | AV1, `--film-grain auto` | +1.5 min (calibration) | top rung 5.8 Mb/s instead of 104.6 Mb/s, 81% of the grain given back |

The cost grows with the digest (capped at 40 s), not with the title length. An
exhaustive search on the full title grows with the title length (about 2 hours
for the 10-minute title).

Plan a margin of ~7% on `BANDWIDTH`: on the long title, full-title bitrates
came out 3–7% above the rungs' planned bitrates with a uniform digest, and
from 5% below to 6% above with a balanced one
([validation](validation.md#on-real-ladders-ladderval--rungs-only)).
