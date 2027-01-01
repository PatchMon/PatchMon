import { Info } from "lucide-react";
import InfoTooltip from "../../components/ui/InfoTooltip";
import PlusTip from "../../components/ui/PlusTip";
import { LISTED_SCORE_TEXT } from "./vulnUtils";

export const LimitTip = ({ text, side }) => (
	<InfoTooltip content={text} label={text} side={side} className="ml-1" />
);

export const riskTip = (risk) => ({
	tip: (
		<PlusTip text={LISTED_SCORE_TEXT} className="ml-1 align-middle">
			<Info
				className="h-3.5 w-3.5 text-secondary-500 dark:text-white/60"
				aria-hidden="true"
			/>
		</PlusTip>
	),
	name: `Risk score: ${risk} of 100`,
});
