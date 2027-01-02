import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
	useThemeOptional: () => ({ isGlass: false }),
}));

import ActionsSection from "../../components/policies/ActionsSection";
import { inheritanceFor } from "../../utils/policyInheritance";

let latest;
const Editor = ({ initial, ...props }) => {
	const [actions, setActions] = useState(initial);
	latest = actions;
	return (
		<ActionsSection
			settings={{ version: 1, actions }}
			onActionsChange={setActions}
			mode="policy"
			inherit={inheritanceFor({ mode: "policy" })}
			{...props}
		/>
	);
};
const pick = (name) => userEvent.click(screen.getByRole("radio", { name }));

describe("Snapshot before patching", () => {
	it("goes from inherit to on, off and back", async () => {
		render(<Editor />);
		expect(screen.queryByText("If a snapshot cannot be taken")).toBeNull();
		await pick("On");
		expect(latest).toEqual([
			{
				phase: "pre",
				kind: "guest_snapshot",
				on_failure: "block",
				keep_days: 3,
			},
		]);
		expect(screen.getByRole("radio", { name: "Do not patch" })).toBeChecked();
		await pick("Off");
		expect(latest).toEqual([]);
		await pick("Inherit");
		expect(latest).toBeUndefined();
	});

	it("warns when updates may go in with no snapshot", async () => {
		render(<Editor initial={[{ kind: "guest_snapshot", phase: "pre" }]} />);
		await pick("Patch anyway");
		expect(latest[0].on_failure).toBe("continue");
		expect(screen.getByText(/no snapshot to go back to/)).toBeVisible();
	});

	it("lets the number of days be cleared and typed", async () => {
		render(
			<Editor
				initial={[{ kind: "guest_snapshot", phase: "pre", keep_days: 3 }]}
			/>,
		);
		const days = screen.getByLabelText("Keep the snapshot for");
		await userEvent.clear(days);
		expect("keep_days" in latest[0]).toBe(false);
		await userEvent.type(days, "7");
		expect(latest[0].keep_days).toBe(7);
	});

	it("shows a refused value next to its field, and says what was tried on clusters", () => {
		render(
			<Editor
				initial={[{ kind: "guest_snapshot", phase: "pre", keep_days: 20 }]}
				errors={{ "actions[0].keep_days": "must be between 1 and 14" }}
			/>,
		);
		expect(screen.getAllByText("must be between 1 and 14")).toHaveLength(1);
		expect(screen.getByText(/Works on clusters too/)).toBeVisible();
	});

	it("cannot be changed without permission", () => {
		render(<Editor disabled />);
		expect(screen.getByRole("radio", { name: "On" })).toBeDisabled();
	});
});
