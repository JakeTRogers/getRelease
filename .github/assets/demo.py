#!/usr/bin/env python3
"""Draw demo.svg, the animated terminal in the README.

To change the demo, edit LINES and run:

    python3 .github/assets/demo.py

LINES is real getRelease output with the noisier lines left out. Check a line
against the tool before you change it, and update the image's alt text in the
README to match.
"""

from html import escape
from pathlib import Path

# The session: what kind of line it is, its text, and the second it appears.
# Commands are typed out. None leaves a gap.
LINES = [
    ("command", "getRelease junegunn/fzf", 0.4),
    ("detail", "Fetching latest release for junegunn/fzf...", 2.2),
    ("detail", "  Release: 0.75.0 (v0.75.0)", 2.6),
    ("detail", "  -> fzf-0.75.0-linux_amd64.tar.gz (2.2 MB, auto-selected, single match)", 2.8),
    ("result", "Installed junegunn/fzf v0.75.0 -> /usr/local/bin/fzf", 3.7),
    None,
    ("command", "getRelease upgrade --all", 4.6),
    ("detail", "==> sharkdp/bat", 6.4),
    ("result", "Upgraded sharkdp/bat from v0.26.1 to v0.27.0", 7.2),
    None,
    ("detail", "==> cli/cli", 7.7),
    ("result", "Staying at v2.106.0: 2 newer release(s) inside the 10-day cooldown", 8.0),
    None,
    ("detail", "==> junegunn/fzf", 8.5),
    ("result", "Already at the latest release (v0.75.0)", 8.8),
    None,
    ("result", "Summary: 3 checked, 1 upgraded, 2 unchanged, 0 failed", 9.3),
]

LOOP = 15.0  # seconds until the demo starts over
TYPING = 1.25  # seconds it takes to type a command

WIDTH = 720
LEFT, TOP = 24, 66  # where the first line starts
LINE_HEIGHT, GAP = 21, 11.55
CHAR = 8.43  # width of one character in the 14px font

BACKGROUND, BORDER, TEXT = "#0d1117", "#30363d", "#c9d1d9"
STYLE = f"""text{{font:14px ui-monospace,SFMono-Regular,'SF Mono',Menlo,Consolas,'Liberation Mono',monospace;fill:{TEXT};white-space:pre}}
.detail{{fill:#8b949e}}.result{{fill:#f0f6fc}}.command{{fill:#f0f6fc;font-weight:600}}.prompt{{fill:#3fb950;font-weight:600}}.cover{{opacity:0}}"""


def at(second):
    """Return second as a percentage of the loop, for a keyframe."""
    return f"{second / LOOP * 100:.2f}%"


def appear(name, second):
    """Return the CSS that shows the element called name from second until the loop ends."""
    return (
        f"@keyframes {name}{{0%,{at(second)}{{opacity:0}}{at(second + 0.01)},97%{{opacity:1}}99%,100%{{opacity:0}}}}"
        f"#{name}{{animation:{name} {LOOP}s infinite}}"
    )


def type_out(name, second, characters, width):
    """Return the CSS that slides the cover called name off a command, a character at a time."""
    done = second + TYPING
    start, end = "transform:translateX(0)", f"transform:translateX({width:.0f}px)"
    return (
        f"@keyframes {name}{{0%,{at(second - 0.01)}{{{start};opacity:0}}"
        f"{at(second)}{{{start};opacity:1;animation-timing-function:steps({characters})}}"
        f"{at(done)}{{{end};opacity:1}}{at(done + 0.25)},100%{{{end};opacity:0}}}}"
        f"#{name}{{animation:{name} {LOOP}s infinite}}"
    )


def draw(lines):
    """Return the SVG of a terminal that plays lines."""
    css, body, y = [], [], TOP
    for number, line in enumerate(lines):
        if line is None:
            y += GAP
            continue
        kind, text, second = line
        css.append(appear(f"l{number}", second))
        if kind == "command":
            x, width = LEFT + 2 * CHAR, len(text) * CHAR + 4
            css.append(type_out(f"c{number}", second, len(text), width))
            body.append(
                f'<g id="l{number}"><text x="{LEFT}" y="{y:.0f}" class="prompt">$</text>'
                f'<text x="{x:.1f}" y="{y:.0f}" class="command">{escape(text)}</text></g>'
                f'<g id="c{number}" class="cover"><rect x="{x:.1f}" y="{y - 15:.0f}" width="{width:.0f}" height="20" fill="{BACKGROUND}"/>'
                f'<rect x="{x:.1f}" y="{y - 14:.0f}" width="8" height="18" fill="{TEXT}"/></g>'
            )
        else:
            body.append(f'<text id="l{number}" x="{LEFT}" y="{y:.0f}" class="{kind}" xml:space="preserve">{escape(text)}</text>')
        y += LINE_HEIGHT
    height = round(y + 6)
    buttons = "".join(f'<circle cx="{cx}" cy="17.5" r="5.5" fill="{BORDER}"/>' for cx in (22, 41, 60))
    return "\n".join(
        [
            f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {WIDTH} {height}" width="{WIDTH}" height="{height}" role="img">',
            f"<style>{STYLE}",
            *css,
            "@media (prefers-reduced-motion:reduce){*{animation:none!important}}</style>",
            f'<rect x=".5" y=".5" width="{WIDTH - 1}" height="{height - 1}" rx="10" fill="{BACKGROUND}" stroke="{BORDER}"/>',
            f'<path d="M.5 34.5h{WIDTH - 1}" stroke="{BORDER}"/>{buttons}',
            *body,
            "</svg>\n",
        ]
    )


if __name__ == "__main__":
    Path(__file__).with_name("demo.svg").write_text(draw(LINES), encoding="utf-8")
