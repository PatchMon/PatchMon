import {
	cveAlsoText,
	isReachBlocked,
	ONLY_WAY,
	reachText,
	serviceAddress,
} from "../../utils/licenceReach";

const ConnectionHelp = ({
	state,
	status,
	message = "The installation did not finish.",
	unreachable = false,
	withOffline = false,
}) => {
	const text = reachText(state, status);
	const blocked = isReachBlocked(state) || (!text && unreachable);
	const lines = text
		? [text.reason, text.todo]
		: [
				message,
				unreachable &&
					`For the licence, allow outbound connections from this server to ${serviceAddress(status)}.`,
			];
	if (blocked) {
		lines.push(cveAlsoText(status));
		if (withOffline && !status?.offline_files) lines.push(ONLY_WAY);
	}
	return (
		<div className="flex flex-col gap-2 [overflow-wrap:anywhere]">
			{lines.filter(Boolean).map((line) => (
				<p key={line}>{line}</p>
			))}
		</div>
	);
};

export default ConnectionHelp;
