import { Server } from "lucide-react";

const ClientNoHosts = () => (
	<section className="text-center">
		<Server
			className="mx-auto mb-4 h-12 w-12 text-secondary-400"
			aria-hidden="true"
		/>
		<h2 className="mb-2 text-lg font-medium text-secondary-900 dark:text-white">
			No hosts yet
		</h2>
		<p className="text-secondary-600 dark:text-secondary-300">
			Your provider has not shared any hosts with you yet.
		</p>
	</section>
);

export default ClientNoHosts;
