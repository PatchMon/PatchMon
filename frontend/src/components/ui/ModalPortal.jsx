import { createPortal } from "react-dom";

// Layout's z-10 content wrapper is a stacking context, so a modal inside it would sit under the sidebar.
const ModalPortal = ({ children }) => createPortal(children, document.body);

export default ModalPortal;
