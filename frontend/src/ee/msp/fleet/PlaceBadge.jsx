import { CLIENT_PLACES } from "./clientPlaces";

const PlaceBadge = ({ place }) => (
	<span className="badge-secondary w-fit whitespace-nowrap">
		{CLIENT_PLACES.find(({ key }) => key === place)?.name ?? place}
	</span>
);

export default PlaceBadge;
