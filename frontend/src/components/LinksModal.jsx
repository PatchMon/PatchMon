import { ExternalLink, Link2, Star, X } from "lucide-react";
import { useRef } from "react";
import { ICON_COLORS, ICON_MAP, useCommunityLinks } from "./CommunityLinks";
import ModalPortal from "./ui/ModalPortal";
import { useDialogFocus } from "./ui/useDialogFocus";

const RESOURCE_IDS = [
	"docs",
	"roadmap",
	"github_issues",
	"website",
	"trust",
	"billing",
];
const COMMUNITY_IDS = [
	"discord",
	"github",
	"linkedin",
	"youtube",
	"email",
	"buymeacoffee",
];

const displayUrl = (url = "") =>
	url.startsWith("mailto:")
		? url.slice("mailto:".length)
		: url.replace(/^https?:\/\//, "").replace(/\/$/, "");

const statText = (link) => {
	if (!link.stat || link.id === "email") return null;
	if (link.statLabel === "stars") return `${link.stat} stars`;
	if (link.statLabel === "members") return `${link.stat} members`;
	return link.stat;
};

const LinkRow = ({ link, onDonate }) => {
	const Icon = ICON_MAP[link.id] || ExternalLink;
	const isMailto = link.url?.startsWith("mailto:");
	const stat = statText(link);
	const handleClick = (e) => {
		if (link.id === "buymeacoffee" && onDonate) {
			e.preventDefault();
			onDonate();
		}
	};

	return (
		<a
			href={link.url || undefined}
			target={isMailto ? undefined : "_blank"}
			rel={isMailto ? undefined : "noopener noreferrer"}
			onClick={handleClick}
			className="flex items-center gap-3 rounded-lg border border-secondary-200 bg-white px-3 py-2.5 min-h-[44px] transition-colors hover:bg-secondary-50 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 dark:border-secondary-600 dark:bg-secondary-800 dark:hover:bg-secondary-700"
		>
			<Icon
				className={`h-5 w-5 flex-shrink-0 text-secondary-600 dark:text-white ${ICON_COLORS[link.id] || ""}`}
			/>
			<span className="flex-1 min-w-0">
				<span className="block text-sm font-medium text-secondary-900 dark:text-white truncate">
					{link.label}
				</span>
				<span className="block text-xs text-secondary-500 dark:text-white/70 truncate">
					{displayUrl(link.url)}
				</span>
			</span>
			{stat && (
				<span className="flex flex-shrink-0 items-center gap-1 text-xs font-medium text-secondary-600 dark:text-secondary-300">
					{link.statLabel === "stars" && (
						<Star className="h-3.5 w-3.5 fill-current text-yellow-500" />
					)}
					{stat}
				</span>
			)}
		</a>
	);
};

const LinksModal = ({ isOpen, onClose, onDonate }) => {
	const { links } = useCommunityLinks();
	const panelRef = useRef(null);
	useDialogFocus(panelRef, { isOpen, onClose });

	if (!isOpen) return null;

	const pick = (ids) =>
		ids.map((id) => links.find((l) => l.id === id)).filter(Boolean);
	const known = [...RESOURCE_IDS, ...COMMUNITY_IDS];
	const sections = [
		{ title: "Resources", items: pick(RESOURCE_IDS) },
		{
			title: "Community",
			items: [
				...pick(COMMUNITY_IDS),
				...links.filter((l) => !known.includes(l.id)),
			],
		},
	].filter((s) => s.items.length);

	return (
		<ModalPortal>
			<div className="fixed inset-0 z-[120] flex items-center justify-center bg-black/50 p-4">
				<button
					type="button"
					className="fixed inset-0 cursor-default"
					onClick={onClose}
					aria-label="Close links"
					tabIndex={-1}
				/>
				<div
					ref={panelRef}
					role="dialog"
					aria-modal="true"
					aria-labelledby="links-modal-title"
					className="relative z-10 flex w-full max-w-2xl max-h-[85vh] flex-col rounded-lg bg-white shadow-xl dark:bg-secondary-800"
				>
					<div className="flex flex-shrink-0 items-center justify-between border-b border-secondary-200 px-6 py-4 dark:border-secondary-600">
						<h3
							id="links-modal-title"
							className="flex items-center gap-2 text-lg font-medium text-secondary-900 dark:text-white"
						>
							<Link2 className="h-5 w-5 text-primary-600" />
							Links
						</h3>
						<button
							type="button"
							onClick={onClose}
							className="rounded p-1 text-secondary-400 hover:bg-secondary-100 hover:text-secondary-600 dark:hover:bg-secondary-700 min-h-[44px] min-w-[44px] flex items-center justify-center"
							aria-label="Close"
						>
							<X className="h-5 w-5" />
						</button>
					</div>
					<div className="flex-1 space-y-5 overflow-y-auto px-6 py-4">
						{sections.length === 0 && (
							<p className="text-sm text-secondary-500 dark:text-white/70">
								Links are unavailable right now.
							</p>
						)}
						{sections.map((section) => (
							<div key={section.title}>
								<h4 className="mb-2 text-xs font-semibold uppercase tracking-wider text-secondary-500 dark:text-white/80">
									{section.title}
								</h4>
								<div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
									{section.items.map((link) => (
										<LinkRow key={link.id} link={link} onDonate={onDonate} />
									))}
								</div>
							</div>
						))}
					</div>
				</div>
			</div>
		</ModalPortal>
	);
};

export default LinksModal;
