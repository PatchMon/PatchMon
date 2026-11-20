import api from "./api";

const enc = encodeURIComponent;

export const calendarKeys = {
	all: ["calendar"],
	events: (params) => ["calendar", "events", params],
	feeds: ["calendar", "feeds"],
	allFeeds: ["calendar", "feeds", "all"],
};

export const calendarAPI = {
	events: (params, { signal } = {}) =>
		api.get("/calendar/events", { params, signal }).then((res) => res.data),
	feeds: () => api.get("/calendar/feeds").then((res) => res.data?.feeds ?? []),
	allFeeds: () =>
		api.get("/calendar/feeds/all").then((res) => res.data?.feeds ?? []),
	createFeed: (body) =>
		api.post("/calendar/feeds", body).then((res) => res.data),
	updateFeed: (id, body) =>
		api.patch(`/calendar/feeds/${enc(id)}`, body).then((res) => res.data),
	regenerateFeed: (id) =>
		api.post(`/calendar/feeds/${enc(id)}/regenerate`).then((res) => res.data),
	deleteFeed: (id) => api.delete(`/calendar/feeds/${enc(id)}`),
};

export const feedUrl = (path) =>
	path
		? `${window.location.origin}${path.startsWith("/") ? "" : "/"}${path}`
		: "";

export const calendarErrorCode = (error) => {
	const data = error?.response?.data;
	return data?.code || data?.error || "";
};
