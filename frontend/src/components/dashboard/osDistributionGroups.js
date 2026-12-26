const UNKNOWN_FAMILY = "Unknown";
const UNKNOWN_VERSION = "Unknown version";

const FAMILY_HUES = [
	["proxmox", 28],
	["ubuntu", 20],
	["debian", 335],
	["red hat", 2],
	["rhel", 2],
	["rocky", 145],
	["alma", 185],
	["centos", 265],
	["fedora", 220],
	["windows", 250],
	["freebsd", 300],
	["suse", 160],
	["alpine", 200],
	["arch", 175],
	["oracle", 30],
	["amazon", 40],
	["macos", 280],
	["darwin", 280],
];

const hashHue = (text) => {
	let h = 0;
	for (let i = 0; i < text.length; i += 1) {
		h = (h * 31 + text.charCodeAt(i)) % 360;
	}
	return h;
};

export const familyHue = (familyKey) => {
	const hit = FAMILY_HUES.find(([needle]) => familyKey.includes(needle));
	return hit ? hit[1] : hashHue(familyKey);
};

const hslToRgb = (h, s, l) => {
	const sat = s / 100;
	const lig = l / 100;
	const k = (n) => (n + h / 30) % 12;
	const a = sat * Math.min(lig, 1 - lig);
	const f = (n) =>
		lig - a * Math.max(-1, Math.min(k(n) - 3, Math.min(9 - k(n), 1)));
	return [f(0) * 255, f(8) * 255, f(4) * 255];
};

const relativeLuminance = ([r, g, b]) => {
	const lin = (v) => {
		const c = v / 255;
		return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
	};
	return 0.2126 * lin(r) + 0.7152 * lin(g) + 0.0722 * lin(b);
};

export const segmentTone = (hue, rank, count, grey = false) => {
	const step = count > 1 ? Math.min(7, 24 / (count - 1)) : 0;
	const lightness = Math.round(32 + rank * step);
	const saturation = grey ? 8 : 62;
	const lum = relativeLuminance(hslToRgb(hue, saturation, lightness));
	return {
		background: `hsl(${hue} ${saturation}% ${lightness}%)`,
		color: lum > 0.32 ? "#0f172a" : "#ffffff",
	};
};

export const buildOsHostsHref = (osType, osVersion) => {
	const params = new URLSearchParams();
	params.set("osFilter", String(osType).toLowerCase());
	if (osVersion && osVersion !== UNKNOWN_VERSION) {
		params.set("osVersionFilter", osVersion);
	}
	params.set("showFilters", "true");
	return `/hosts?${params.toString()}`;
};

export const formatHosts = (count) =>
	`${count.toLocaleString("en-GB")} ${count === 1 ? "host" : "hosts"}`;

export const formatShare = (count, total) =>
	total > 0 ? `${((count / total) * 100).toFixed(1)}%` : "0.0%";

export const versionLabelFits = (segmentPx, label) =>
	segmentPx >= label.length * 6.5 + 14;

const byCountThenText = (a, b) =>
	b.count - a.count ||
	String(b.version ?? b.label).localeCompare(
		String(a.version ?? a.label),
		"en",
		{
			numeric: true,
		},
	);

export const groupOsDistribution = (items, { maxFamilies = 6 } = {}) => {
	const families = new Map();
	let total = 0;

	for (const item of Array.isArray(items) ? items : []) {
		const count = Number(item?.count) || 0;
		if (count <= 0) continue;
		const typeText = (item.os_type || item.name || "").trim();
		const familyName = typeText || UNKNOWN_FAMILY;
		const key = familyName.toLowerCase();
		const version = (item.os_version ?? "").toString().trim();
		total += count;

		let family = families.get(key);
		if (!family) {
			family = {
				key,
				name: familyName,
				osType: familyName,
				total: 0,
				byVersion: new Map(),
				biggest: 0,
			};
			families.set(key, family);
		}
		family.total += count;
		if (count > family.biggest) {
			family.biggest = count;
			family.name = familyName;
			family.osType = familyName;
		}
		family.byVersion.set(version, (family.byVersion.get(version) || 0) + count);
	}

	const built = Array.from(families.values())
		.map((family) => {
			const segments = Array.from(family.byVersion.entries())
				.map(([version, count]) => ({
					version,
					label: version || UNKNOWN_VERSION,
					count,
				}))
				.sort(byCountThenText)
				.map((segment) => ({
					...segment,
					id: `${family.key}::${segment.version}`,
					href: buildOsHostsHref(family.osType, segment.version),
				}));
			return {
				key: family.key,
				name: family.name,
				total: family.total,
				href: buildOsHostsHref(family.osType),
				isOther: false,
				segments,
			};
		})
		.sort((a, b) => b.total - a.total || a.name.localeCompare(b.name));

	const visible = built.slice(0, maxFamilies);
	const rest = built.slice(maxFamilies);
	let other = null;
	if (rest.length === 1) {
		visible.push(rest[0]);
	} else if (rest.length > 1) {
		other = {
			key: "__other__",
			name: "Other",
			total: rest.reduce((sum, f) => sum + f.total, 0),
			href: null,
			isOther: true,
			segments: rest.map((f) => ({
				id: `other::${f.key}`,
				version: "",
				label: f.name,
				count: f.total,
				href: f.href,
			})),
		};
	}

	const rows = other ? [...visible, other] : visible;
	const max = rows.reduce((m, r) => Math.max(m, r.total), 0);
	return { total, max, rows, collapsedFamilies: rest.length };
};

const TOP_OS_SLICES = 5;

export const topOsSlices = (items, limit = TOP_OS_SLICES) => {
	const all = (Array.isArray(items) ? items : [])
		.map((item) => {
			const count = Number(item?.count) || 0;
			const osType = (item?.os_type || item?.name || "").trim();
			const label = (item?.name || "").trim() || osType || UNKNOWN_FAMILY;
			return {
				key: `${osType}::${item?.os_version ?? ""}::${label}`,
				label,
				count,
				href: osType ? buildOsHostsHref(osType, item?.os_version) : null,
			};
		})
		.filter((slice) => slice.count > 0)
		.sort((a, b) => b.count - a.count || a.label.localeCompare(b.label));
	if (all.length <= limit + 1) return { slices: all, others: [] };
	return { slices: all.slice(0, limit), others: all.slice(limit) };
};
