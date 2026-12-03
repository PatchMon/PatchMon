import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import GettingStarted, {
	shouldShowGettingStarted,
} from "../../components/dashboard/GettingStarted";

const renderPanel = (props) =>
	render(
		<MemoryRouter>
			<GettingStarted
				canAddHost
				canManageGroups
				canManagePolicies
				onAddHost={vi.fn()}
				{...props}
			/>
		</MemoryRouter>,
	);

describe("shouldShowGettingStarted", () => {
	it("shows only when the server reports zero hosts outside edit mode", () => {
		expect(shouldShowGettingStarted({ cards: { totalHosts: 0 } }, false)).toBe(
			true,
		);
		expect(shouldShowGettingStarted({ cards: { totalHosts: 1 } }, false)).toBe(
			false,
		);
		expect(shouldShowGettingStarted({ cards: { totalHosts: 0 } }, true)).toBe(
			false,
		);
		expect(shouldShowGettingStarted(undefined, false)).toBe(false);
		expect(shouldShowGettingStarted({ cards: {} }, false)).toBe(false);
	});
});

describe("GettingStarted", () => {
	it("opens the Add Host wizard from the call to action", () => {
		const onAddHost = vi.fn();
		renderPanel({ onAddHost });
		fireEvent.click(
			screen.getByRole("button", { name: "Add your first host" }),
		);
		expect(onAddHost).toHaveBeenCalledTimes(1);
	});

	it("links the next steps the user is allowed to take", () => {
		renderPanel();
		expect(
			screen.getByRole("link", { name: /Create a host group/ }),
		).toHaveAttribute("href", "/settings/host-groups");
		expect(
			screen.getByRole("link", { name: /Set up a host policy/ }),
		).toHaveAttribute("href", "/policies");
	});

	it("hides actions the user has no permission for", () => {
		renderPanel({
			canAddHost: false,
			canManageGroups: false,
			canManagePolicies: false,
		});
		expect(
			screen.queryByRole("button", { name: "Add your first host" }),
		).toBeNull();
		expect(screen.queryByText("Next steps")).toBeNull();
		expect(
			screen.getByText(/Ask someone who can manage hosts to add one/),
		).toBeInTheDocument();
	});

	it("shows only the policy step without host management", () => {
		renderPanel({ canAddHost: false, canManageGroups: false });
		expect(screen.queryByRole("link", { name: /host group/ })).toBeNull();
		expect(
			screen.getByRole("link", { name: /Set up a host policy/ }),
		).toBeInTheDocument();
	});
});
