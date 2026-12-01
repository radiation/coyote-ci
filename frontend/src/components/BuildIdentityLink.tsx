import { Link } from "react-router-dom";
import { formatBuildIdentity } from "../utils/build";

export function BuildIdentityLink({
  id,
  number,
  jobName,
  search = "",
}: {
  id: string;
  number?: number | null;
  jobName?: string | null;
  search?: string;
}) {
  return (
    <Link to={{ pathname: `/builds/${id}`, search }}>
      {formatBuildIdentity(id, number, jobName)}
    </Link>
  );
}
