import { ArrowLeft } from "lucide-react";
import { useEffect, useRef } from "react";
import { Link } from "react-router-dom";
import { SUPPORT_PATH } from "../../utils/supportTickets";

export const BackToTickets = () => (
	<Link
		to={SUPPORT_PATH}
		className="inline-flex min-h-[44px] w-fit items-center gap-2 text-sm font-medium text-primary-600 hover:underline dark:text-primary-400"
	>
		<ArrowLeft className="h-4 w-4" aria-hidden="true" />
		All tickets
	</Link>
);

export const ViewHeading = ({ id, focus, children }) => {
	const ref = useRef(null);
	useEffect(() => {
		if (focus) ref.current?.focus();
	}, [focus]);
	return (
		<h2
			id={id}
			ref={ref}
			tabIndex={-1}
			className="break-words text-lg font-medium text-secondary-900 focus:outline-none dark:text-white"
		>
			{children}
		</h2>
	);
};
