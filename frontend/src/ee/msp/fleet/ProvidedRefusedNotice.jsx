import FleetNotice from "./FleetNotice";
import { providedRefusalText } from "./providedText";

const ProvidedRefusedNotice = ({ refused, provider }) => (
	<FleetNotice tone="danger" role="status">
		<p className="font-medium">
			{refused.reason === "revoked"
				? "Your licence has been revoked."
				: "Your licence is suspended."}
		</p>
		<p>{providedRefusalText(refused, provider)}</p>
	</FleetNotice>
);

export default ProvidedRefusedNotice;
