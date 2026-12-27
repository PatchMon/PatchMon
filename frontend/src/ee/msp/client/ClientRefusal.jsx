import FleetNotice from "../fleet/FleetNotice";
import { refusalText } from "./clientActions";

const show = (element) => element?.scrollIntoView?.({ block: "nearest" });

const ClientRefusal = ({ error, fallback }) =>
	error ? (
		<div ref={show}>
			<FleetNotice tone="info" role="status">
				{refusalText(error, fallback)}
			</FleetNotice>
		</div>
	) : null;

export default ClientRefusal;
