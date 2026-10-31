import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import Toggle from "../../components/ui/Toggle";

const Controlled = (props) => {
	const [on, setOn] = useState(false);
	return <Toggle checked={on} onChange={setOn} {...props} />;
};

describe("Toggle", () => {
	it("is a switch named by its label and described by its description", () => {
		render(
			<Controlled label="Reduce motion" description="Turn off animations" />,
		);
		const sw = screen.getByRole("switch", { name: "Reduce motion" });
		expect(sw).toHaveAttribute("aria-checked", "false");
		expect(sw).toHaveAccessibleDescription("Turn off animations");
	});

	it("toggles on click, Space and Enter", async () => {
		const user = userEvent.setup();
		render(<Controlled label="Auto-update" />);
		const sw = screen.getByRole("switch", { name: "Auto-update" });
		await user.click(sw);
		expect(sw).toHaveAttribute("aria-checked", "true");
		sw.focus();
		await user.keyboard(" ");
		expect(sw).toHaveAttribute("aria-checked", "false");
		await user.keyboard("{Enter}");
		expect(sw).toHaveAttribute("aria-checked", "true");
	});

	it("toggles when the visible label is clicked", async () => {
		const user = userEvent.setup();
		render(<Controlled label="Enable alerts" />);
		await user.click(screen.getByText("Enable alerts"));
		expect(screen.getByRole("switch")).toHaveAttribute("aria-checked", "true");
	});

	it("does nothing when disabled or loading", async () => {
		const user = userEvent.setup();
		const onChange = vi.fn();
		const { rerender } = render(
			<Toggle checked={false} onChange={onChange} label="Locked" disabled />,
		);
		await user.click(screen.getByRole("switch"));
		expect(screen.getByRole("switch")).toBeDisabled();
		rerender(
			<Toggle checked={false} onChange={onChange} label="Locked" loading />,
		);
		await user.click(screen.getByRole("switch"));
		expect(screen.getByRole("switch")).toHaveAttribute("aria-busy", "true");
		expect(onChange).not.toHaveBeenCalled();
	});

	it("supports an aria-label when there is no visible label", () => {
		render(
			<Toggle
				checked
				onChange={() => {}}
				ariaLabel="Agent auto-update"
				size="sm"
			/>,
		);
		expect(
			screen.getByRole("switch", { name: "Agent auto-update" }),
		).toHaveAttribute("aria-checked", "true");
	});
});
