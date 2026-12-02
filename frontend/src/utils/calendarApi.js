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
	roleFeedCount: (role) =>
		api
			.get(`/permissions/roles/${enc(role)}/calendar-feeds`)
			.then((res) => res.data),
	userFeedCount: (userId) =>
		api
			.get(`/auth/admin/users/${enc(userId)}/calendar-feeds`)
			.then((res) => res.data),
};

export const keepsCalendarFeeds = (perms) =>
	Boolean(perms?.can_view_calendar && perms?.can_subscribe_calendar);

const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;

const noRestore = (users) =>
	`giving the access back does not restore the links: ${
		users > 1 ? "the owners have" : "the owner has"
	} to create new feeds.`;

export const feedDeletionMessage = (feeds, users) =>
	`This deletes ${plural(feeds, "calendar feed")}${
		users > 1 ? ` belonging to ${plural(users, "user")}` : ""
	}. Calendar apps subscribed to ${feeds === 1 ? "it stop" : "them stop"} updating, and ${noRestore(users)}`;

export const feedCheckFailedMessage = (who) =>
	`Could not check whether ${who} calendar feeds. If so, saving deletes them, calendar apps subscribed to them stop updating, and ${noRestore(2)}`;

export const feedUrl = (path) =>
	path
		? `${window.location.origin}${path.startsWith("/") ? "" : "/"}${path}`
		: "";

export const calendarErrorCode = (error) => {
	const data = error?.response?.data;
	return data?.code || data?.error || "";
};
