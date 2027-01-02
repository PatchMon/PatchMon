import { Star } from "lucide-react";
import { useAuth } from "../../contexts/AuthContext";
import { useClientMode } from "../../ee/msp/useClientMode";
import Tooltip from "../ui/Tooltip";
import {
	FAVOURITES_FULL_TEXT,
	FAVOURITES_NOT_LOADED_TEXT,
	useFavouriteHosts,
} from "./useFavouriteHosts";

export const useCanFavouriteHosts = () => {
	const clientMode = useClientMode();
	const { canViewHosts } = useAuth();
	return !clientMode && canViewHosts?.() === true;
};

export const FavouriteStarButton = ({
	hostId,
	hostName,
	pressed,
	loaded,
	full,
	onToggle,
}) => {
	const blocked = !loaded
		? FAVOURITES_NOT_LOADED_TEXT
		: full && !pressed
			? FAVOURITES_FULL_TEXT
			: null;
	return (
		<Tooltip
			content={
				blocked || (pressed ? "Remove from favourites" : "Add to favourites")
			}
			variant={blocked ? "explainer" : "label"}
		>
			<button
				type="button"
				aria-pressed={pressed}
				aria-disabled={blocked ? true : undefined}
				aria-label={`Favourite ${hostName || "this host"}`}
				onClick={(e) => {
					e.preventDefault();
					e.stopPropagation();
					if (!blocked) onToggle(hostId);
				}}
				className={`inline-flex flex-shrink-0 items-center justify-center min-h-[44px] min-w-[44px] md:min-h-0 md:min-w-0 md:p-1 rounded transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 ${
					pressed
						? "text-primary-600 dark:text-primary-400"
						: "text-secondary-500 dark:text-secondary-300"
				} ${
					blocked
						? "opacity-50 cursor-not-allowed"
						: "hover:text-primary-700 hover:bg-secondary-100 dark:hover:text-primary-300 dark:hover:bg-secondary-700"
				}`}
			>
				<Star
					className={`h-5 w-5 md:h-4 md:w-4 ${pressed ? "fill-current" : ""}`}
					aria-hidden="true"
				/>
			</button>
		</Tooltip>
	);
};

const ConnectedStar = ({ hostId, hostName, onToggled }) => {
	const { isFavourite, loaded, full, toggle } = useFavouriteHosts();
	return (
		<FavouriteStarButton
			hostId={hostId}
			hostName={hostName}
			pressed={isFavourite(hostId)}
			loaded={loaded}
			full={full}
			onToggle={(id) => {
				toggle(id);
				onToggled?.(id);
			}}
		/>
	);
};

const FavouriteStar = (props) =>
	useCanFavouriteHosts() ? <ConnectedStar {...props} /> : null;

export default FavouriteStar;
