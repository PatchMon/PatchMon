import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { ScheduleSection } from "../../components/policies/PolicySettingsSections";
import { setSetting, settingsForWrite } from "../../utils/policySettings";

vi.mock("../../contexts/ThemeContext", () => ({
	useTheme: () => ({ isGlass: false }),
}));

const setup = (schedule, { mode = "policy", inherited } = {}) => {
	const seen = { settings: { version: 1, schedule } };
	const Harness = () => {
		const [settings, setSettings] = useState(seen.settings);
		seen.settings = settings;
		return (
			<ScheduleSection
				settings={settings}
				mode={mode}
				inherited={inherited}
				errors={{}}
				onChange={(...args) => setSettings((s) => setSetting(s, ...args))}
			/>
		);
	};
	render(<Harness />);
	return () =>
		settingsForWrite(seen.settings, {
			inherited,
			override: mode === "override",
		}).schedule;
};

describe.each(["policy", "override"])(
	"manual start in the %s editor",
	(mode) => {
		it("shows a stored delay and keeps it when something else is saved", async () => {
			const user = userEvent.setup();
			const saved = setup(
				{ trigger: "manual", patch_delay_type: "delayed", delay_minutes: 30 },
				{ mode },
			);
			expect(screen.getByLabelText("Delay of manual runs")).toHaveValue(30);
			await user.click(screen.getByText("Security only"));
			expect(saved()).toEqual({
				trigger: "manual",
				patch_delay_type: "delayed",
				delay_minutes: 30,
				scope: "security",
			});
		});

		it("sets a fixed time with its time zone", async () => {
			const user = userEvent.setup();
			const saved = setup({ trigger: "manual" }, { mode });
			await user.click(screen.getByText("At a fixed time"));
			await user.type(screen.getByLabelText("Manual runs start at"), "02:30");
			await user.selectOptions(screen.getByLabelText("Time zone"), "UTC");
			expect(saved()).toEqual({
				trigger: "manual",
				patch_delay_type: "fixed_time",
				fixed_time_utc: "02:30",
				timezone: "UTC",
			});
		});

		it("shows one delay field when the trigger and manual runs share it", () => {
			setup(
				{
					trigger: "on_available_delay",
					patch_delay_type: "delayed",
					delay_minutes: 60,
				},
				{ mode },
			);
			expect(
				screen.getByLabelText("Delay, automatic and manual runs"),
			).toHaveValue(60);
			expect(screen.queryByLabelText("Delay of manual runs")).toBeNull();
			expect(screen.getByText(/One number for both/)).toBeInTheDocument();
		});
	},
);

it("keeps the trigger's delay apart from an inherited manual start", () => {
	const saved = setup(
		{ trigger: "on_available_delay", delay_minutes: 15 },
		{ mode: "override", inherited: { patch_delay_type: "delayed" } },
	);
	expect(screen.getByLabelText("Delay")).toHaveValue(15);
	expect(screen.queryByText(/One number for both/)).toBeNull();
	expect(saved()).toEqual({ trigger: "on_available_delay", delay_minutes: 15 });
});

it("asks for a number when the delay is set here", () => {
	setup({ patch_delay_type: "delayed" });
	expect(
		screen.getByText(
			"Enter a number. It is not inherited when the delay is set here.",
		),
	).toBeInTheDocument();
});

it("pads a stored time so the field can show it", () => {
	setup({ patch_delay_type: "fixed_time", fixed_time_utc: "2:00" });
	expect(screen.getByLabelText("Manual runs start at")).toHaveValue("02:00");
});
