package browsertest

// FontsLoaded holds once the stylesheet's face is in use; the fallback font
// is narrower, so widths measured before it would flatter the layout.
const FontsLoaded = `(document.fonts.load("13px Manrope"), document.fonts.check("13px Manrope") && document.fonts.status === "loaded")`

// Scheme makes the page see prefers-color-scheme: light or dark.
func (b *Browser) Scheme(scheme string) {
	b.T.Helper()
	b.Call("Emulation.setEmulatedMedia", map[string]any{
		"features": []map[string]string{{"name": "prefers-color-scheme", "value": scheme}},
	}, nil)
}

// LowContrast lists every visible element with text of its own whose
// colour falls below 4.5:1 against what lies beneath it (docs/web-design.md
// §2.7), one per line; empty when all read. A disabled button is the one
// exception WCAG allows.
func (b *Browser) LowContrast() string {
	b.T.Helper()
	return b.Text(lowContrast)
}

// The backgrounds of the element and its ancestors are composited down to
// the canvas on html.
const lowContrast = `(() => {
	const rgba = (s) => {
		const m = s.match(/[\d.]+/g);
		return m ? [+m[0], +m[1], +m[2], m.length > 3 ? +m[3] : 1] : [0, 0, 0, 0];
	};
	const over = (top, under) => {
		const a = top[3];
		return [0, 1, 2].map((i) => top[i] * a + under[i] * (1 - a)).concat(1);
	};
	const lum = (c) => {
		const [r, g, b] = c.slice(0, 3).map((v) => { v /= 255; return v <= 0.03928 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; });
		return 0.2126 * r + 0.7152 * g + 0.0722 * b;
	};
	const bad = [];
	for (const e of document.querySelectorAll("body *")) {
		if (e.matches(".btn[disabled], .btn[disabled] *")) continue;
		const own = [...e.childNodes].some((n) => n.nodeType === Node.TEXT_NODE && n.textContent.trim());
		if (!own || !e.getClientRects().length || getComputedStyle(e).visibility === "hidden") continue;
		const layers = [];
		for (let a = e; a; a = a.parentElement) {
			const bg = rgba(getComputedStyle(a).backgroundColor);
			if (bg[3] > 0) layers.push(bg);
			if (bg[3] === 1) break;
		}
		let under = [255, 255, 255, 1];
		for (const l of layers.reverse()) under = over(l, under);
		const fg = over(rgba(getComputedStyle(e).color), under);
		const [hi, lo] = [lum(fg), lum(under)].sort((x, y) => y - x);
		const ratio = (hi + 0.05) / (lo + 0.05);
		if (ratio < 4.5) bad.push(e.tagName.toLowerCase() + "." + [...e.classList].join(".") + " " + JSON.stringify(e.textContent.trim().slice(0, 40)) + " " + ratio.toFixed(2));
	}
	return bad.join("\n");
})()`
