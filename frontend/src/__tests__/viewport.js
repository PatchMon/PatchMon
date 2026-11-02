const DESKTOP_MIN_WIDTH = 768;

export const setViewport = (width) => {
	const listeners = new Set();
	const evaluate = (query) => {
		const min = /min-width:\s*(\d+)px/.exec(query);
		return min ? width >= Number(min[1]) : false;
	};
	window.matchMedia = (query) => ({
		get matches() {
			return evaluate(query);
		},
		media: query,
		onchange: null,
		addListener: (cb) => listeners.add(cb),
		removeListener: (cb) => listeners.delete(cb),
		addEventListener: (_type, cb) => listeners.add(cb),
		removeEventListener: (_type, cb) => listeners.delete(cb),
		dispatchEvent: () => false,
	});
	return {
		resize(nextWidth) {
			width = nextWidth;
			for (const cb of listeners) cb({ matches: width >= DESKTOP_MIN_WIDTH });
		},
	};
};

export const DESKTOP_WIDTH = 1280;
export const MOBILE_WIDTH = 390;
