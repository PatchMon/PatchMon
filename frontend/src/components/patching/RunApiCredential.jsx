import { startedByCredential } from "../../utils/runOutcome";

const RunApiCredential = ({
	run,
	className = "",
	colour = "text-secondary-600 dark:text-secondary-300",
}) =>
	run.api_credential_name ? (
		<span
			className={`block text-xs whitespace-normal [overflow-wrap:anywhere] ${colour} ${className}`}
		>
			{startedByCredential(run)}
		</span>
	) : null;

export default RunApiCredential;
