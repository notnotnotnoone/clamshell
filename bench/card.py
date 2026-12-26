"""Render docs/assets/bench-card.png from bench/results/sessions.csv.

    python bench/card.py

Needs Chrome or Edge installed; uses it headless to take the picture.
"""
import csv
import math
import shutil
import statistics
import subprocess
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SESSIONS = ROOT / "bench" / "results" / "sessions.csv"
OUT = ROOT / "docs" / "assets" / "bench-card.png"
W, H = 1040, 572

# Two-sided 95% Student t, by degrees of freedom.
T95 = {1: 12.706, 2: 4.303, 3: 3.182, 4: 2.776, 5: 2.571, 6: 2.447,
       7: 2.365, 8: 2.306, 9: 2.262, 10: 2.228, 11: 2.201}

# Same half-block lettering as Wordmark("coma") in tui/art.go.
WORDMARK = ["▄███▄ ▄███▄ █▄ ▄█ ▄███▄",
            "██ ▀▀ ██ ██ █ ▀ █ ██▄██",
            "▀███▀ ▀███▀ █   █ ██ ██"]


def load():
    with SESSIONS.open(encoding="utf-8-sig", newline="") as f:
        rows = list(csv.DictReader(f))
    if len(rows) < 2:
        raise SystemExit("Need at least 2 paired sessions.")
    col = lambda name: [float(r[name]) for r in rows]
    mean = lambda name: statistics.mean(col(name))
    delta = col("delta_w")
    n = len(rows)
    ci = T95.get(n - 1, 1.96) * statistics.stdev(delta) / math.sqrt(n)
    return {
        "n": n,
        "minutes": col("minutes_arm")[0],
        "base": mean("baseline_w"),
        "coma": mean("coma_w"),
        "pct": 100 * statistics.mean(delta) / mean("baseline_w"),
        "lo": statistics.mean(delta) - ci,
        "hi": statistics.mean(delta) + ci,
        "rt_base": mean("baseline_runtime_h"),
        "rt_coma": mean("coma_runtime_h"),
        "charge": mean("baseline_pct"),
        "cap": mean("baseline_cap_pct"),
    }


def wordmark(px):
    """Draw the half-block art as SVG squares: each character is 1 wide, 2 tall."""
    rects = []
    for row, line in enumerate(WORDMARK):
        for x, ch in enumerate(line):
            halves = {"█": (0, 1), "▀": (0,), "▄": (1,)}.get(ch, ())
            for h in halves:
                rects.append(f'<rect x="{x}" y="{row * 2 + h}" width="1.04" height="1.04"/>')
    width = len(WORDMARK[0])
    return (f'<svg width="{width * px}" height="{6 * px}" viewBox="0 0 {width} 6">'
            f'<linearGradient id="g" gradientUnits="userSpaceOnUse" x1="0" x2="{width}">'
            '<stop offset="0" stop-color="#9AB4D4"/><stop offset=".5" stop-color="#F2E6D8"/>'
            '<stop offset="1" stop-color="#E89B60"/></linearGradient>'
            f'<g fill="url(#g)">{"".join(rects)}</g></svg>')


def backdrop():
    """The digit texture behind the TUI's normal mode."""
    lines = []
    for y in range(26):
        lines.append(" ".join(str((x * (1 + y % 7) + y * 3) % 10) for x in range(62)))
    return "\n".join(lines)


def page(d):
    bar = 560
    coma_w = bar * d["coma"] / d["base"]
    return f"""<!doctype html><meta charset="utf-8"><style>
* {{ margin:0; padding:0; box-sizing:border-box }}
body {{ width:{W}px; height:{H}px; overflow:hidden; background:#0D1017; color:#DDE4EE;
       font:16px "Cascadia Mono","Cascadia Code",Consolas,monospace }}
.win {{ position:absolute; inset:28px; border-radius:12px; overflow:hidden; border:1px solid #272C37 }}
.bar {{ height:38px; background:#151923; display:flex; align-items:center; gap:8px; padding-left:16px;
       color:#8B9BB2; font-size:13px }}
.bar i {{ width:11px; height:11px; border-radius:50% }}
.bar span {{ margin-left:8px }}
.sky {{ position:relative; height:{H - 96}px; overflow:hidden;
       background:linear-gradient(#0A162B,#1E3D6E 25%,#8294A8 50%,#E8AE7E 75%,#D56D37) }}
pre {{ position:absolute; top:2px; left:2px; font:18px/21px inherit; font-family:inherit; color:#fff; opacity:.13 }}
.card {{ position:absolute; inset:30px 44px; background:#0F1B33; border:1px solid #4C668C;
        border-radius:10px; padding:28px 40px }}
.top {{ display:flex; justify-content:space-between; align-items:center }}
.tag {{ color:#8B9BB2; text-align:right; line-height:1.6 }}
.heroes {{ display:flex; gap:56px; margin:26px 0 24px; padding-bottom:22px; border-bottom:1px solid #2B3D5E }}
.big {{ font-size:60px; line-height:1.1; font-weight:600; color:#F5EDE4; white-space:nowrap }}
.big em {{ font-style:normal; color:#E8AE7E }}
.cap {{ color:#8B9BB2; margin-top:4px }}
.row {{ display:flex; align-items:center; margin-bottom:12px }}
.row b {{ width:150px; font-weight:400 }}
.fill {{ height:24px; border-radius:0 4px 4px 0 }}
.val {{ margin-left:14px; font-weight:600; color:#F5EDE4 }}
.foot {{ margin-top:20px; color:#8B9BB2; font-size:14px; line-height:1.7 }}
</style>
<div class="win">
 <div class="bar"><i style="background:#FF5F57"></i><i style="background:#FEBC2E"></i><i style="background:#28C840"></i><span>coma bench</span></div>
 <div class="sky"><pre>{backdrop()}</pre>
  <div class="card">
   <div class="top">{wordmark(8)}<div class="tag">battery benchmark<br>Windows laptop</div></div>
   <div class="heroes">
    <div><div class="big"><em>−{d["pct"]:.0f}%</em></div><div class="cap">battery draw</div></div>
    <div><div class="big">{d["rt_base"]:.1f}h → <em>{d["rt_coma"]:.1f}h</em></div>
         <div class="cap">projected time left from ~{d["charge"]:.0f}% charge</div></div>
   </div>
   <div class="row"><b>without Coma</b><div class="fill" style="width:{bar}px;background:#6B7F9F"></div><span class="val">{d["base"]:.2f} W</span></div>
   <div class="row"><b>Coma Mode</b><div class="fill" style="width:{coma_w:.0f}px;background:#E8AE7E"></div><span class="val">{d["coma"]:.2f} W</span></div>
   <div class="foot">{d["n"]} paired runs · {d["minutes"]:.0f} min per side · screen off in both<br>
    saving {d["lo"]:.1f}–{d["hi"]:.1f} W (95% CI) · CPU already capped at {d["cap"]:.0f}% without Coma</div>
  </div>
 </div>
</div>"""


def browser():
    for p in (shutil.which("chrome"), r"C:\Program Files\Google\Chrome\Application\chrome.exe",
              r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe"):
        if p and Path(p).exists():
            return p
    raise SystemExit("Chrome or Edge not found.")


def main():
    data = load()
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as tmp:
        html = Path(tmp) / "card.html"
        html.write_text(page(data), encoding="utf-8")
        OUT.unlink(missing_ok=True)
        subprocess.run([browser(), "--headless=new", "--disable-gpu", "--hide-scrollbars",
                        f"--user-data-dir={tmp}/profile", "--force-device-scale-factor=2",
                        f"--window-size={W},{H}", f"--screenshot={OUT}", html.as_uri()],
                       check=True, capture_output=True, timeout=90)
    if not OUT.exists():
        raise SystemExit("Browser did not write the image.")
    print(f"Wrote {OUT}")


if __name__ == "__main__":
    main()
