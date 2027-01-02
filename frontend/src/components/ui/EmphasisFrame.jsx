const EmphasisFrame = ({ active = true, className = "", children }) => {
	if (!active) return children;
	return (
		<span className={`emphasis-frame ${className}`}>
			<span aria-hidden="true" className="emphasis-ring" />
			{children}
		</span>
	);
};

export default EmphasisFrame;
