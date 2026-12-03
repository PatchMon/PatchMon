import { ArrowRight, Folder, Plus, ScrollText, Server } from "lucide-react";
import { Link } from "react-router-dom";

export const shouldShowGettingStarted = (stats, editing) =>
	!editing && stats?.cards?.totalHosts === 0;

const NextStep = ({ to, icon: Icon, title, description }) => (
	<li>
		<Link
			to={to}
			className="flex items-start gap-3 rounded-lg border border-secondary-200 dark:border-secondary-600 p-4 min-h-[44px] text-left hover:bg-secondary-50 dark:hover:bg-secondary-700 transition-colors"
		>
			<Icon className="h-5 w-5 flex-shrink-0 text-primary-600 dark:text-primary-400 mt-0.5" />
			<span className="flex-1 min-w-0">
				<span className="block text-sm font-medium text-secondary-900 dark:text-white">
					{title}
				</span>
				<span className="block text-sm text-secondary-600 dark:text-secondary-300 mt-1">
					{description}
				</span>
			</span>
			<ArrowRight className="h-4 w-4 flex-shrink-0 text-secondary-400 mt-1" />
		</Link>
	</li>
);

const GettingStarted = ({
	canAddHost,
	canManageGroups,
	canManagePolicies,
	onAddHost,
}) => {
	const steps = [
		canManageGroups && {
			to: "/settings/host-groups",
			icon: Folder,
			title: "Create a host group",
			description:
				"Group hosts by role or environment so you can filter and patch them together.",
		},
		canManagePolicies && {
			to: "/policies",
			icon: ScrollText,
			title: "Set up a host policy",
			description:
				"Decide when hosts are patched, whether they reboot and whether runs need approval.",
		},
	].filter(Boolean);

	return (
		<section
			aria-labelledby="getting-started-title"
			className="card p-6 sm:p-10 max-w-3xl mx-auto w-full"
		>
			<div className="text-center">
				<Server className="h-12 w-12 text-secondary-400 mx-auto mb-4" />
				<h2
					id="getting-started-title"
					className="text-lg font-medium text-secondary-900 dark:text-white mb-2"
				>
					Add your first host
				</h2>
				<p className="text-secondary-600 dark:text-secondary-300 mb-6">
					{canAddHost
						? "Hosts report their updates to PatchMon through an agent. The Add Host wizard gives you the install command to run on each one."
						: "Hosts report their updates to PatchMon through an agent. Ask someone who can manage hosts to add one."}
				</p>
				{canAddHost && (
					<button
						type="button"
						onClick={onAddHost}
						className="btn-primary flex items-center gap-2 mx-auto min-h-[44px] md:min-h-0"
					>
						<Plus className="h-4 w-4" />
						Add your first host
					</button>
				)}
			</div>
			{steps.length > 0 && (
				<div className="mt-8 pt-6 border-t border-secondary-200 dark:border-secondary-600">
					<h3 className="text-sm font-medium text-secondary-900 dark:text-white mb-3">
						Next steps
					</h3>
					<ul className="flex flex-col gap-3">
						{steps.map((step) => (
							<NextStep key={step.to} {...step} />
						))}
					</ul>
				</div>
			)}
		</section>
	);
};

export default GettingStarted;
