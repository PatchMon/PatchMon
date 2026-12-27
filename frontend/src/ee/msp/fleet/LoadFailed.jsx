import FleetNotice from "./FleetNotice";
import { clientErrorText } from "./fleetText";

const LoadFailed = ({ error, onRetry }) => (
	<FleetNotice role="alert">
		<p>{clientErrorText(error, "Could not load the clients.")}</p>
		<button
			type="button"
			onClick={() => onRetry()}
			className="mt-1 min-h-[44px] font-medium underline md:min-h-0"
		>
			Try again
		</button>
	</FleetNotice>
);

export default LoadFailed;
