import { Link, type LinkProps } from "react-router-dom";
import { useSessionLinkReplace } from "../hooks/useHierNav";

/** Link to a session page; replaces the history entry when already on a session page. */
export function SessionLink(props: LinkProps) {
  const replace = useSessionLinkReplace();
  return <Link replace={replace} {...props} />;
}
