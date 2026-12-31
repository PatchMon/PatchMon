const listeners = new Set();
let timer = null;

const tick = () => {
	for (const listener of [...listeners]) listener();
};

export const subscribeToSeconds = (listener) => {
	listeners.add(listener);
	timer ??= setInterval(tick, 1000);
	return () => {
		listeners.delete(listener);
		if (listeners.size > 0) return;
		clearInterval(timer);
		timer = null;
	};
};
