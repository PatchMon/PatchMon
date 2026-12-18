import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { SegmentedField } from "../../components/policies/PolicyFields";
import SegmentedControl, {
	nextIndex,
	shouldStack,
	stackSpans,
} from "../../components/ui/SegmentedControl";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));

const OPTIONS = [
	{ value: "manual", label: "Manual" },
	{ value: "on_available", label: "When available" },
	{ value: "recurring", label: "Recurring" },
];

const Harness = ({ initial, onChange = () => {}, ...rest }) => {
	const [value, setValue] = useState(initial);
	return (
		<SegmentedControl
			ariaLabel="Trigger"
			value={value}
			options={OPTIONS}
			onChange={(v) => {
				setValue(v);
				onChange(v);
			}}
			{...rest}
		/>
	);
};

describe("SegmentedControl", () => {
	it("is a radio group with every option visible and the value checked", () => {
		render(<Harness initial="on_available" />);
		const group = screen.getByRole("radiogroup", { name: "Trigger" });
		expect(group).toBeTruthy();
		const radios = screen.getAllByRole("radio");
		expect(radios.map((r) => r.textContent)).toEqual([
			"Manual",
			"When available",
			"Recurring",
		]);
		expect(radios.map((r) => r.getAttribute("aria-checked"))).toEqual([
			"false",
			"true",
			"false",
		]);
		expect(radios.map((r) => r.tabIndex)).toEqual([-1, 0, -1]);
	});

	it("sets the selected option in semibold and the others in medium", () => {
		render(<Harness initial="on_available" />);
		const selected = screen.getByRole("radio", { name: "When available" });
		expect(selected).toHaveClass("font-semibold");
		expect(selected).not.toHaveClass("font-medium");
		expect(screen.getByRole("radio", { name: "Manual" })).toHaveClass(
			"font-medium",
		);
	});

	it("selects on click", async () => {
		const onChange = vi.fn();
		render(<Harness initial="manual" onChange={onChange} />);
		await userEvent.click(screen.getByRole("radio", { name: "Recurring" }));
		expect(onChange).toHaveBeenCalledWith("recurring");
		expect(
			screen
				.getByRole("radio", { name: "Recurring" })
				.getAttribute("aria-checked"),
		).toBe("true");
	});

	it("moves and selects with the arrow keys, wrapping round, and Home and End", async () => {
		const onChange = vi.fn();
		render(<Harness initial="manual" onChange={onChange} />);
		screen.getByRole("radio", { name: "Manual" }).focus();
		await userEvent.keyboard("{ArrowRight}");
		expect(document.activeElement.textContent).toBe("When available");
		await userEvent.keyboard("{ArrowLeft}{ArrowLeft}");
		expect(document.activeElement.textContent).toBe("Recurring");
		await userEvent.keyboard("{Home}");
		expect(document.activeElement.textContent).toBe("Manual");
		await userEvent.keyboard("{End}");
		expect(onChange.mock.calls.map((c) => c[0])).toEqual([
			"on_available",
			"manual",
			"recurring",
			"manual",
			"recurring",
		]);
	});

	it("does nothing when disabled", async () => {
		const onChange = vi.fn();
		render(<Harness initial="manual" onChange={onChange} disabled />);
		await userEvent.click(screen.getByRole("radio", { name: "Recurring" }));
		expect(onChange).not.toHaveBeenCalled();
	});

	it("computes the next index", () => {
		expect(nextIndex("ArrowDown", 2, 3)).toBe(0);
		expect(nextIndex("ArrowUp", 0, 3)).toBe(2);
		expect(nextIndex("Tab", 0, 3)).toBeNull();
	});
});

describe("layout and inherit styling", () => {
	it("stacks groups of four or more into two columns on phones", () => {
		const { container } = render(
			<SegmentedControl
				ariaLabel="Repeats"
				value="daily"
				options={[
					...OPTIONS,
					{ value: "x", label: "X" },
					{ value: "y", label: "Y" },
				]}
				onChange={() => {}}
			/>,
		);
		const group = container.querySelector('[role="radiogroup"]');
		expect(group.className).toContain("grid-cols-2");
		const radios = screen.getAllByRole("radio");
		expect(radios[radios.length - 1].className).toContain("col-span-2");
	});

	it("keeps three options in one row", () => {
		const { container } = render(
			<SegmentedControl
				ariaLabel="T"
				value="manual"
				options={OPTIONS}
				onChange={() => {}}
			/>,
		);
		expect(
			container.querySelector('[role="radiogroup"]').className,
		).not.toContain("grid-cols-2");
	});

	it("styles a selected inherit choice as neutral", () => {
		const { container } = render(
			<SegmentedControl
				ariaLabel="Docker"
				value={undefined}
				options={[
					{ value: undefined, label: "Inherit", neutral: true },
					{ value: true, label: "On" },
				]}
				onChange={() => {}}
			/>,
		);
		const group = container.querySelector('[role="radiogroup"]');
		expect(group.getAttribute("data-tone")).toBeNull();
		expect(screen.getByRole("radio", { name: "Inherit" }).className).toContain(
			"text-secondary-800",
		);
	});
});

describe("SegmentedField", () => {
	it("adds an inherit choice that maps to undefined and shows its hint", async () => {
		const onChange = vi.fn();
		render(
			<SegmentedField
				label="Docker"
				value={true}
				options={[
					{ value: true, label: "On" },
					{ value: false, label: "Off" },
				]}
				inheritLabel="Inherit"
				inheritHint="Inherit uses the host's policy."
				onChange={onChange}
			/>,
		);
		const group = screen.getByRole("radiogroup", { name: "Docker" });
		expect(group).toBeTruthy();
		expect(screen.queryByText("Inherit uses the host's policy.")).toBeNull();
		await userEvent.click(screen.getByRole("radio", { name: "Inherit" }));
		expect(onChange).toHaveBeenCalledWith(undefined);
	});

	it("shows the hint while inheriting and marks errors", () => {
		render(
			<SegmentedField
				label="Trigger"
				value={undefined}
				options={OPTIONS}
				inheritLabel="Inherit"
				inheritHint="Inherit uses the Default policy: Manual."
				error="must be one of manual"
				onChange={() => {}}
			/>,
		);
		expect(
			screen
				.getByRole("radio", { name: "Inherit" })
				.getAttribute("aria-checked"),
		).toBe("true");
		expect(screen.getByText("must be one of manual")).toBeTruthy();
		expect(screen.getByRole("radiogroup").getAttribute("aria-invalid")).toBe(
			"true",
		);
	});
});

describe("nextIndex with disabled options", () => {
	it("skips disabled options in both directions and from Home and End", () => {
		const disabled = (i) => i === 1 || i === 3;
		expect(nextIndex("ArrowRight", 0, 4, disabled)).toBe(2);
		expect(nextIndex("ArrowLeft", 2, 4, disabled)).toBe(0);
		expect(nextIndex("End", 0, 4, disabled)).toBe(2);
		expect(nextIndex("Home", 2, 4, (i) => i === 0)).toBe(1);
		expect(nextIndex("ArrowRight", 0, 2, () => true)).toBeNull();
	});
});

describe("phone stacking rules", () => {
	it("stacks three options when their labels are long", () => {
		expect(
			shouldStack([
				{ label: "Inherit" },
				{ label: "Run automatically" },
				{ label: "Wait for approval" },
			]),
		).toBe(true);
		expect(
			shouldStack([{ label: "Inherit" }, { label: "On" }, { label: "Off" }]),
		).toBe(false);
	});

	it("gives long labels a full row and never leaves a gap", () => {
		const labels = [
			"Inherit",
			"Manual",
			"When updates are available",
			"After a delay",
			"Recurring window",
		];
		expect(stackSpans(labels.map((label) => ({ label })))).toEqual([
			false,
			false,
			true,
			false,
			false,
		]);
		expect(
			stackSpans(
				["Inherit", "Never", "If required"].map((label) => ({ label })),
			),
		).toEqual([false, false, true]);
		expect(
			stackSpans(
				["Inherit", "When updates are available", "Manual"].map((label) => ({
					label,
				})),
			),
		).toEqual([true, true, true]);
	});
});
