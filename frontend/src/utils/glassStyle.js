export const UI_STYLES = ["classic", "glass"];
export const DEFAULT_UI_STYLE = "glass";

export const normaliseUiStyle = (value) =>
	UI_STYLES.includes(value) ? value : DEFAULT_UI_STYLE;

export const hexToRgba = (hex, alpha) => {
	if (typeof hex !== "string") return null;
	let h = hex.trim().replace(/^#/, "");
	if (h.length === 3) {
		h = h
			.split("")
			.map((c) => c + c)
			.join("");
	}
	if (!/^[0-9a-f]{6}$/i.test(h)) return null;
	const n = Number.parseInt(h, 16);
	return `rgba(${(n >> 16) & 255}, ${(n >> 8) & 255}, ${n & 255}, ${alpha})`;
};

const toHsl = (hex) => {
	const rgba = hexToRgba(hex, 1);
	if (!rgba) return null;
	const [r, g, b] = rgba
		.slice(5, -1)
		.split(",")
		.slice(0, 3)
		.map((v) => Number(v) / 255);
	const max = Math.max(r, g, b);
	const min = Math.min(r, g, b);
	const l = (max + min) / 2;
	const d = max - min;
	if (d === 0) return [0, 0, l];
	const s = d / (1 - Math.abs(2 * l - 1));
	let h;
	if (max === r) h = ((g - b) / d) % 6;
	else if (max === g) h = (b - r) / d + 2;
	else h = (r - g) / d + 4;
	return [(h * 60 + 360) % 360, s, l];
};

const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));

export const tuneAmbientColour = (hex, isDark) => {
	const hsl = toHsl(hex);
	if (!hsl) return "#3b82f6";
	const [h, s, l] = hsl;
	const sat =
		s < 0.08
			? s * 3
			: clamp(s * (isDark ? 1.5 : 1.7), isDark ? 0.55 : 0.68, 0.95);
	const light = isDark ? clamp(l, 0.32, 0.5) : clamp(l + 0.15, 0.62, 0.74);
	return `hsl(${Math.round(h)} ${Math.round(sat * 100)}% ${Math.round(light * 100)}%)`;
};

export const ambientColours = (themeConfig, isDark = true) => {
	const x = themeConfig?.login?.xColors ?? [];
	const y = themeConfig?.login?.yColors ?? [];
	return [x[4], y[4], x[3], "#3b82f6"].map((c) =>
		tuneAmbientColour(c ?? "#3b82f6", isDark),
	);
};

const supportsBackdrop = () =>
	typeof CSS !== "undefined" &&
	typeof CSS.supports === "function" &&
	(CSS.supports("backdrop-filter", "blur(1px)") ||
		CSS.supports("-webkit-backdrop-filter", "blur(1px)"));

export const glassShellVars = (isDark, appColours) => {
	const blur = supportsBackdrop();
	const shellBlur = blur ? "blur(20px) saturate(160%)" : "none";
	const buttonBlur = blur ? "blur(10px)" : "none";

	if (isDark) {
		const app = appColours ?? {};
		const tint = (hex, a, fallback) => hexToRgba(hex, a) ?? fallback;
		return {
			"--app-bg-primary": app.bgPrimary ?? "#0f172a",
			"--sidebar-bg": tint(
				app.bgPrimary,
				blur ? 0.45 : 0.9,
				"rgba(15,23,42,0.6)",
			),
			"--sidebar-blur": shellBlur,
			"--topbar-bg": tint(
				app.bgPrimary,
				blur ? 0.4 : 0.9,
				"rgba(15,23,42,0.55)",
			),
			"--topbar-blur": shellBlur,
			"--button-bg": "rgba(255, 255, 255, 0.08)",
			"--button-blur": buttonBlur,
			"--card-bg": tint(app.cardBg, 0.64, "rgba(30,41,59,0.64)"),
			"--card-border": "rgba(255, 255, 255, 0.12)",
			"--card-bg-hover": tint(app.bgTertiary, 0.55, "rgba(51,65,85,0.55)"),
			"--theme-button-bg":
				"color-mix(in srgb, var(--glass-surface-solid) 94%, #fff)",
			"--theme-button-hover":
				"color-mix(in srgb, var(--glass-surface-solid) 88%, #fff)",
			"--glass-surface-solid": tint(app.cardBg, 1, "#1e293b"),
			"--glass-surface-strong": tint(
				app.cardBg,
				blur ? 0.94 : 0.98,
				"rgba(30,41,59,0.94)",
			),
		};
	}

	return {
		"--app-bg-primary": "#eef2f7",
		"--sidebar-bg": blur
			? "rgba(255, 255, 255, 0.8)"
			: "rgba(255,255,255,0.96)",
		"--sidebar-blur": shellBlur,
		"--topbar-bg": blur
			? "rgba(255, 255, 255, 0.55)"
			: "rgba(255,255,255,0.96)",
		"--topbar-blur": shellBlur,
		"--button-bg": "rgba(255, 255, 255, 0.6)",
		"--button-blur": buttonBlur,
		"--card-bg": "rgba(255, 255, 255, 0.88)",
		"--card-border": "rgba(15, 23, 42, 0.08)",
		"--card-bg-hover": "rgba(255, 255, 255, 0.94)",
		"--theme-button-bg": "rgba(255, 255, 255, 0.6)",
		"--theme-button-hover": "rgba(255, 255, 255, 0.85)",
		"--glass-surface-solid": "#ffffff",
		"--glass-surface-strong": blur
			? "rgba(255, 255, 255, 0.94)"
			: "rgba(255, 255, 255, 0.98)",
	};
};

export const GLASS_ONLY_VARS = [
	"--glass-surface-strong",
	"--glass-surface-solid",
];

export const clearShellVars = (root) => {
	for (const name of Object.keys(glassShellVars(true, null))) {
		root.style.removeProperty(name);
	}
};
