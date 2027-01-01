import { describe, expect, it } from "vitest";
import { approvalHint } from "../../utils/approvalHint";

const fresh = {};
const held = { held: true };
const dry = { dryRun: true };
const out = { leftOut: true };

describe("approvalHint", () => {
	it.each([
		["nothing chosen", [], ""],
		["one host", [fresh], ""],
		["a dry run", [dry], "The dry run of this host is used."],
		[
			"a second approver",
			[held],
			"This host's policy needs another person's approval, so its run waits for approval.",
		],
		[
			"one of three with a second approver",
			[held, fresh, fresh],
			"The policies of 1 of 3 hosts need another person's approval, so the runs on that host wait for approval.",
		],
		[
			"all with a second approver",
			[held, held],
			"The policies of these hosts need another person's approval, so their runs wait for approval.",
		],
		[
			"the only host left out",
			[{ ...held, ...out }],
			"1 host is left out; the Submit step says why.",
		],
		[
			"the held host left out",
			[{ ...held, ...out }, fresh, fresh],
			"1 host is left out; the Submit step says why.",
		],
	])("Approve now, %s", (_, hosts, text) => {
		expect(approvalHint("approve_now", hosts)).toBe(text);
	});

	it.each([
		[
			"one host",
			[fresh],
			"If no one else can approve this run, it starts without waiting for approval.",
		],
		[
			"several hosts",
			[fresh, fresh],
			"A run that no one else can approve starts without waiting for approval.",
		],
		["a second approver", [held], ""],
		[
			"a dry run, which always waits",
			[dry],
			"The dry run of this host is used.",
		],
		[
			"a mix",
			[{ ...dry, ...held }, held, fresh, out, out],
			"The dry runs of 1 of 3 hosts are used. Where no second person is needed, a run that no one else can approve starts without waiting. 2 hosts are left out; the Submit step says why.",
		],
	])("Submit for approval, %s", (_, hosts, text) => {
		expect(approvalHint("submit", hosts)).toBe(text);
	});
});
