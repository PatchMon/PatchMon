import { cleanup, configure } from "@testing-library/react";
import { afterEach, vi } from "vitest";
import "@testing-library/jest-dom";

configure({ asyncUtilTimeout: 5000 });

// Cleanup after each test
afterEach(() => {
	cleanup();
});

// Mock HTMLCanvasElement.getContext - jsdom doesn't implement canvas; required by Chart.js and xterm.js
HTMLCanvasElement.prototype.getContext = vi.fn(() => ({
	canvas: { width: 0, height: 0 },
	clearRect: vi.fn(),
	fillRect: vi.fn(),
	strokeRect: vi.fn(),
	beginPath: vi.fn(),
	closePath: vi.fn(),
	moveTo: vi.fn(),
	lineTo: vi.fn(),
	arc: vi.fn(),
	fill: vi.fn(),
	stroke: vi.fn(),
	save: vi.fn(),
	restore: vi.fn(),
	scale: vi.fn(),
	translate: vi.fn(),
	rotate: vi.fn(),
	drawImage: vi.fn(),
	createLinearGradient: vi.fn(() => ({
		addColorStop: vi.fn(),
	})),
	createRadialGradient: vi.fn(() => ({
		addColorStop: vi.fn(),
	})),
	measureText: vi.fn(() => ({ width: 0 })),
	setTransform: vi.fn(),
	getImageData: vi.fn(() => ({ data: [] })),
	putImageData: vi.fn(),
	fillText: vi.fn(),
	strokeText: vi.fn(),
	clip: vi.fn(),
	setLineDash: vi.fn(),
	getLineDash: vi.fn(() => []),
	resetTransform: vi.fn(),
	bezierCurveTo: vi.fn(),
	quadraticCurveTo: vi.fn(),
	rect: vi.fn(),
	isPointInPath: vi.fn(() => false),
}));

// jsdom's selector engine reads .host on a node and all its parents for every CSS rule, and a link
// parses its URL each time. Without this cache, getByRole on a page of links is slow enough to time out.
const anchorHost = Object.getOwnPropertyDescriptor(
	HTMLAnchorElement.prototype,
	"host",
);
const hosts = new Map();
Object.defineProperty(HTMLAnchorElement.prototype, "host", {
	...anchorHost,
	get() {
		const href = this.getAttribute("href");
		if (!hosts.has(href)) hosts.set(href, anchorHost.get.call(this));
		return hosts.get(href);
	},
});

// Mock WebSocket - use vi.fn() so tests can assert WebSocket.mock.calls / .mock.results
const WebSocketImpl = class WebSocket {
	constructor(url) {
		this.url = url;
		this.readyState = WebSocketImpl.CONNECTING;
		this.onopen = null;
		this.onclose = null;
		this.onerror = null;
		this.onmessage = null;
		this.send = vi.fn().mockImplementation(function send(_data) {
			if (this.readyState !== WebSocketImpl.OPEN) {
				throw new Error("WebSocket is not open");
			}
		});
		this.close = vi.fn().mockImplementation(function close() {
			this.readyState = WebSocketImpl.CLOSED;
			if (this.onclose) {
				this.onclose({ code: 1000, reason: "Normal closure" });
			}
		});
	}

	// Helper methods for testing
	_simulateOpen() {
		this.readyState = WebSocketImpl.OPEN;
		if (this.onopen) {
			this.onopen();
		}
	}

	_simulateMessage(data) {
		if (this.onmessage) {
			this.onmessage({ data });
		}
	}

	_simulateError(error) {
		if (this.onerror) {
			this.onerror(error);
		}
	}
};

WebSocketImpl.CONNECTING = 0;
WebSocketImpl.OPEN = 1;
WebSocketImpl.CLOSING = 2;
WebSocketImpl.CLOSED = 3;

// Use a regular function so `new WebSocket(url)` works (arrow functions can't be constructors)
// biome-ignore lint/complexity/useArrowFunction: constructor must be a regular function
global.WebSocket = vi.fn().mockImplementation(function (url) {
	return new WebSocketImpl(url);
});
global.WebSocket.CONNECTING = 0;
global.WebSocket.OPEN = 1;
global.WebSocket.CLOSING = 2;
global.WebSocket.CLOSED = 3;
if (typeof window !== "undefined") {
	window.WebSocket = global.WebSocket;
}

// Mock localStorage
const localStorageMock = {
	getItem: vi.fn(),
	setItem: vi.fn(),
	removeItem: vi.fn(),
	clear: vi.fn(),
};
global.localStorage = localStorageMock;

// Mock window.matchMedia
Object.defineProperty(window, "matchMedia", {
	writable: true,
	value: vi.fn().mockImplementation((query) => ({
		matches: false,
		media: query,
		onchange: null,
		addListener: vi.fn(),
		removeListener: vi.fn(),
		addEventListener: vi.fn(),
		removeEventListener: vi.fn(),
		dispatchEvent: vi.fn(),
	})),
});
