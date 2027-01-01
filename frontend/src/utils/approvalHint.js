const secondApprover = (held, total) => {
	if (held === 0) return "";
	if (total === 1)
		return "This host's policy needs another person's approval, so its run waits for approval.";
	return held === total
		? "The policies of these hosts need another person's approval, so their runs wait for approval."
		: `The policies of ${held} of ${total} hosts need another person's approval, so the runs on ${held === 1 ? "that host" : "those hosts"} wait for approval.`;
};

// The server approves a new run at once when no one else could, unless the host's policy needs a second person.
const onlyApprover = (fresh, freshHeld) => {
	if (fresh === freshHeld) return "";
	if (freshHeld > 0)
		return "Where no second person is needed, a run that no one else can approve starts without waiting.";
	return fresh === 1
		? "If no one else can approve this run, it starts without waiting for approval."
		: "A run that no one else can approve starts without waiting for approval.";
};

// hosts: one { leftOut, dryRun, held } each. dryRun: its dry run is used. held: its policy needs a second person.
export const approvalHint = (decision, hosts) => {
	const sent = hosts.filter((h) => !h.leftOut);
	const fresh = sent.filter((h) => !h.dryRun);
	const reused = sent.length - fresh.length;
	const leftOut = hosts.length - sent.length;
	const held = (list) => list.filter((h) => h.held).length;
	return [
		reused > 0 &&
			(sent.length === 1
				? "The dry run of this host is used."
				: `The dry runs of ${reused} of ${sent.length} hosts are used.`),
		decision === "submit"
			? onlyApprover(fresh.length, held(fresh))
			: secondApprover(held(sent), sent.length),
		leftOut > 0 &&
			`${leftOut} ${leftOut === 1 ? "host is" : "hosts are"} left out; the Submit step says why.`,
	]
		.filter(Boolean)
		.join(" ");
};
