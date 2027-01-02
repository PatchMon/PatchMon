import { Chart } from "chart.js";

let query = null;

export const resizeAllCharts = () => {
	for (const chart of Object.values(Chart.instances)) chart.resize();
};

const onChange = () => {
	resizeAllCharts();
	watchDevicePixelRatio();
};

// Chart.js only re-reads devicePixelRatio on a window resize, which does not fire
// when a window moves between displays of different density.
export const watchDevicePixelRatio = () => {
	if (typeof window === "undefined" || !window.matchMedia) return;
	query?.removeEventListener?.("change", onChange);
	query = window.matchMedia(`(resolution: ${window.devicePixelRatio}dppx)`);
	query.addEventListener?.("change", onChange);
};

watchDevicePixelRatio();
