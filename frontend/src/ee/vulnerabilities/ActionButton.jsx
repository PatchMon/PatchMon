const BUTTON =
	"px-2.5 py-0 h-7 min-h-[44px] sm:min-h-[28px] text-xs whitespace-nowrap disabled:opacity-50 disabled:cursor-not-allowed";

const ActionButton = ({ row, actions, onOpen }) => {
	const on = `${row.title} on ${row.hosts.length} ${row.hosts.length === 1 ? "host" : "hosts"}`;
	if (row.canPatch && actions.canPatch) {
		return (
			<button
				type="button"
				onClick={() => actions.patch([row])}
				disabled={actions.patching}
				aria-label={`Patch: ${on}`}
				className={`btn-primary ${BUTTON}`}
			>
				Patch
			</button>
		);
	}
	if (row.kind === "reboot" && actions.canReboot) {
		return (
			<button
				type="button"
				onClick={() => actions.reboot(row)}
				aria-label={`Reboot: ${on}`}
				className={`btn-outline ${BUTTON}`}
			>
				Reboot
			</button>
		);
	}
	const label = row.canPatch ? "Details" : row.button;
	return (
		<button
			type="button"
			onClick={() => onOpen(row)}
			aria-haspopup="dialog"
			aria-label={`${label}: ${on}`}
			className={`btn-outline ${BUTTON}`}
		>
			{label}
		</button>
	);
};

export default ActionButton;
