import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Link, MemoryRouter, useLocation } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import {
	internalLinkTarget,
	useUnsavedChangesGuard,
} from "../../components/policies/useUnsavedChangesGuard";
import { ConfirmProvider } from "../../contexts/ConfirmContext";

const loc = {
	href: "http://app.test/policies/p1?tab=schedule",
	origin: "http://app.test",
	pathname: "/policies/p1",
	search: "?tab=schedule",
};

const click = (href, extra = {}) => {
	const a = document.createElement("a");
	a.setAttribute("href", href);
	for (const [k, v] of Object.entries(extra.attrs || {})) a.setAttribute(k, v);
	document.body.appendChild(a);
	const span = document.createElement("span");
	a.appendChild(span);
	return { target: span, button: 0, defaultPrevented: false, ...extra.event };
};

describe("internalLinkTarget", () => {
	it("returns in-app destinations", () => {
		expect(internalLinkTarget(click("http://app.test/hosts?x=1"), loc)).toBe(
			"/hosts?x=1",
		);
	});

	it("ignores new-tab clicks, other origins, downloads and the same page", () => {
		expect(
			internalLinkTarget(click("/hosts", { event: { metaKey: true } }), loc),
		).toBeNull();
		expect(internalLinkTarget(click("https://other.test/x"), loc)).toBeNull();
		expect(
			internalLinkTarget(click("/x", { attrs: { target: "_blank" } }), loc),
		).toBeNull();
		expect(
			internalLinkTarget(click("/x", { attrs: { download: "" } }), loc),
		).toBeNull();
		expect(
			internalLinkTarget(
				click("http://app.test/policies/p1?tab=schedule"),
				loc,
			),
		).toBeNull();
	});
});

const Page = ({ active, onLinkClick }) => {
	useUnsavedChangesGuard(active);
	const location = useLocation();
	return (
		<div>
			<span data-testid="path">{location.pathname}</span>
			<Link to="/hosts" onClick={onLinkClick}>
				Hosts
			</Link>
		</div>
	);
};

const renderGuard = (active, onLinkClick = vi.fn()) => {
	render(
		<MemoryRouter initialEntries={["/policies/p1"]}>
			<ConfirmProvider>
				<Page active={active} onLinkClick={onLinkClick} />
			</ConfirmProvider>
		</MemoryRouter>,
	);
	return onLinkClick;
};

describe("useUnsavedChangesGuard", () => {
	it("asks before leaving and stays on Keep editing", async () => {
		const onLinkClick = renderGuard(true);
		await userEvent.click(screen.getByRole("link", { name: "Hosts" }));
		expect(await screen.findByText("Leave without saving?")).toBeTruthy();
		await userEvent.click(screen.getByRole("button", { name: "Keep editing" }));
		expect(screen.getByTestId("path").textContent).toBe("/policies/p1");
		expect(onLinkClick).not.toHaveBeenCalled();
	});

	it("replays the link's own click on leave, so its handlers still run", async () => {
		const onLinkClick = renderGuard(true);
		await userEvent.click(screen.getByRole("link", { name: "Hosts" }));
		await userEvent.click(
			await screen.findByRole("button", { name: "Leave without saving" }),
		);
		await waitFor(() =>
			expect(screen.getByTestId("path").textContent).toBe("/hosts"),
		);
		expect(onLinkClick).toHaveBeenCalledTimes(1);
	});

	it("does nothing when there are no changes", async () => {
		const onLinkClick = renderGuard(false);
		await userEvent.click(screen.getByRole("link", { name: "Hosts" }));
		expect(screen.getByTestId("path").textContent).toBe("/hosts");
		expect(onLinkClick).toHaveBeenCalledTimes(1);
	});
});
