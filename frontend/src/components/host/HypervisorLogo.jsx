import { Server } from "lucide-react";
import { SiProxmox } from "react-icons/si";

const LOGOS = {
	proxmox: {
		Icon: SiProxmox,
		className: "text-orange-600 dark:text-orange-400",
	},
};

const HypervisorLogo = ({ platform, className = "h-4 w-4" }) => {
	const known = Object.hasOwn(LOGOS, platform ?? "") ? LOGOS[platform] : null;
	const Icon = known?.Icon ?? Server;
	return (
		<Icon
			aria-hidden="true"
			className={`${className} flex-shrink-0 ${known?.className ?? "text-secondary-400"}`}
		/>
	);
};

export default HypervisorLogo;
