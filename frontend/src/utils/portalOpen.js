import { browserView } from "./accountLink";

export const PORTAL_OPEN_LIMIT_MS = 6 * 1000;

// The tab gives up by itself too, in case this page is closed before the answer comes.
const TAB_LIMIT_SECONDS = 15;

const SCOPE = "portal_link";
const LINK_PATH = "/patchmon/link/open#pmlo1_";

export const opensSignedIn = (status) =>
	status?.available === true &&
	status.me?.status === "linked" &&
	browserView(status.me) === null &&
	Array.isArray(status.me.scopes) &&
	status.me.scopes.includes(SCOPE);

const waiting = new Set();

// For when the person who clicked is no longer the one signed in: every waiting tab goes to its plain page.
export const stopOpening = () => {
	for (const stop of [...waiting]) stop.abort();
};

export const isInvoiceId = (value) => /^[1-9]\d{0,17}$/.test(value ?? "");

const element = (doc, name, props, ...children) => {
	const node = Object.assign(doc.createElement(name), props);
	node.append(...children);
	return node;
};

const fillTab = (tab, href) => {
	tab.opener = null;
	const doc = tab.document;
	doc.documentElement.lang = "en";
	doc.title = "Opening the PatchMon portal";
	doc.head.append(
		element(doc, "meta", { name: "referrer", content: "no-referrer" }),
		element(doc, "meta", {
			name: "viewport",
			content: "width=device-width, initial-scale=1",
		}),
		element(doc, "meta", { name: "color-scheme", content: "light dark" }),
		element(doc, "meta", {
			httpEquiv: "refresh",
			content: `${TAB_LIMIT_SECONDS};url=${href}`,
		}),
	);
	doc.body.style.fontFamily = "system-ui, sans-serif";
	doc.body.style.padding = "2rem";
	doc.body.append(
		element(doc, "p", {}, "Opening the PatchMon portal."),
		element(doc, "a", { href, rel: "noreferrer" }, "Continue without waiting"),
	);
};

// A link clicked inside the tab, because a navigation started from here would send this page as its Referer.
const sendTab = (tab, address) => {
	const link = element(tab.document, "a", {
		href: address,
		rel: "noopener noreferrer",
	});
	tab.document.body.append(link);
	link.click();
	link.remove();
};

const requestAddress = async (request, portalUrl) => {
	const stop = new AbortController();
	let timer;
	waiting.add(stop);
	try {
		const address = await Promise.race([
			request(stop.signal),
			new Promise((_, reject) => {
				timer = setTimeout(
					() => reject(new Error("The portal took too long")),
					PORTAL_OPEN_LIMIT_MS,
				);
				stop.signal.addEventListener("abort", () =>
					reject(new Error("The sign-in has changed")),
				);
			}),
		]);
		if (
			typeof address !== "string" ||
			!/^https:\/\/[^/]+$/.test(portalUrl ?? "") ||
			!address.startsWith(`${portalUrl}${LINK_PATH}`)
		) {
			throw new Error("The portal address is not valid");
		}
		// The sign-in can change between the answer and this line.
		if (stop.signal.aborted) throw new Error("The sign-in has changed");
		return address;
	} finally {
		clearTimeout(timer);
		waiting.delete(stop);
		stop.abort();
	}
};

// Opens the tab at once, inside the click, and returns null when the browser refused it. The address is given to the tab and nowhere else.
export const openInPortal = ({ href, portalUrl, request, onFailed }) => {
	const tab = window.open("", "_blank");
	if (!tab || tab.closed) return null;
	try {
		fillTab(tab, href);
	} catch {
		tab.location.replace(href);
		return Promise.resolve();
	}
	return requestAddress(request, portalUrl)
		.catch((error) => {
			onFailed?.(error);
			return href;
		})
		.then((address) => {
			try {
				sendTab(tab, address);
			} catch {
				// The tab was closed or has already gone to the portal by itself.
			}
		});
};
