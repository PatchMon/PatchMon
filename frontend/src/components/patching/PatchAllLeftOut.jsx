import { Link } from "react-router-dom";
import { chooseLeftOutPath, leftOutLines } from "../../utils/patchAllLeftOut";

const PatchAllLeftOut = ({ leftOut, hostId, canChoose = false, className }) => {
	const lines = leftOutLines(leftOut);
	if (lines.length === 0) return null;
	return (
		<ul
			data-testid="patch-all-left-out"
			className={`space-y-1 text-sm text-secondary-600 dark:text-secondary-300 ${className || ""}`}
		>
			{lines.map(({ reason, text, choose }) => (
				<li key={reason}>
					{text}{" "}
					{choose &&
						(canChoose ? (
							<Link
								to={chooseLeftOutPath(hostId, reason)}
								className="inline-flex items-center min-h-[44px] md:min-h-0 font-medium text-primary-600 dark:text-primary-400 hover:underline"
							>
								{choose}
							</Link>
						) : (
							choose
						))}
				</li>
			))}
		</ul>
	);
};

export default PatchAllLeftOut;
