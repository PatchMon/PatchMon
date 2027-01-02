import { fireEvent, render, screen } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const state = vi.hoisted(() => ({ auth: {}, favourites: {}, client: false }));
vi.mock("../../contexts/AuthContext", () => ({ useAuth: () => state.auth }));
vi.mock("../../ee/msp/useClientMode", () => ({
	useClientMode: () => state.client,
}));
vi.mock("../../components/hosts/useFavouriteHosts", async (importOriginal) => ({
	...(await importOriginal()),
	useFavouriteHosts: () => state.favourites,
}));

import FavouriteStar from "../../components/hosts/FavouriteStar";

const toggle = vi.fn();
const star = () => screen.queryByRole("button", { name: "Favourite web-01" });
const show = (onClick) =>
	render(
		<div onClick={onClick}>
			<FavouriteStar hostId="h1" hostName="web-01" />
		</div>,
	);

beforeEach(() => {
	toggle.mockClear();
	state.client = false;
	state.auth = { canViewHosts: () => true };
	state.favourites = {
		loaded: true,
		full: false,
		isFavourite: () => false,
		toggle,
	};
});

describe("FavouriteStar", () => {
	it("toggles the host without a click on the row", () => {
		const rowClick = vi.fn();
		show(rowClick);
		expect(star()).toHaveAttribute("aria-pressed", "false");
		fireEvent.click(star());
		expect(toggle).toHaveBeenCalledWith("h1");
		expect(rowClick).not.toHaveBeenCalled();
	});

	it("says when the host is a favourite", () => {
		state.favourites.isFavourite = () => true;
		show();
		expect(star()).toHaveAttribute("aria-pressed", "true");
	});

	it("explains the limit and does nothing at 50", () => {
		state.favourites.full = true;
		show();
		fireEvent.focus(star());
		expect(screen.getByRole("tooltip")).toHaveTextContent("up to 50");
		expect(star()).toHaveAttribute("aria-disabled", "true");
		fireEvent.click(star());
		expect(toggle).not.toHaveBeenCalled();
	});

	it("does nothing while the favourites are not loaded", () => {
		state.favourites.loaded = false;
		show();
		fireEvent.click(star());
		expect(toggle).not.toHaveBeenCalled();
	});

	it("is hidden from client users and without the host permission", () => {
		state.client = true;
		const { unmount } = show();
		expect(star()).toBeNull();
		unmount();
		state.client = false;
		state.auth = { canViewHosts: () => false };
		show();
		expect(star()).toBeNull();
	});
});
