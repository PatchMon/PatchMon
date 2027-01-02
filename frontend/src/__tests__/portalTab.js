import { vi } from "vitest";

// An empty tab as window.open gives it. went lists where links clicked inside it lead.
export const blankTab = () => {
	const doc = document.implementation.createHTMLDocument("");
	const went = [];
	doc.addEventListener("click", ({ target }) =>
		went.push({ href: target.href, rel: target.rel }),
	);
	return {
		opener: window,
		document: doc,
		location: { replace: vi.fn() },
		went,
	};
};
