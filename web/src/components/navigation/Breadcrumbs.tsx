import { Breadcrumb } from 'antd';
import { Link, useMatches } from 'react-router';
import { breadcrumbLabel } from '@/app/router/routeHandle';

/** Breadcrumb trail built from the `handle.breadcrumb` of matched routes. */
export function Breadcrumbs() {
  const matches = useMatches();
  const crumbs = matches
    .map((match) => ({ path: match.pathname, label: breadcrumbLabel(match.handle, match.params) }))
    .filter((crumb): crumb is { path: string; label: string } => crumb.label !== undefined);

  if (crumbs.length === 0) {
    return null;
  }

  return (
    <Breadcrumb
      items={crumbs.map((crumb, index) => ({
        key: crumb.path,
        title:
          index === crumbs.length - 1 ? (
            <span aria-current="page">{crumb.label}</span>
          ) : (
            <Link to={crumb.path}>{crumb.label}</Link>
          ),
      }))}
    />
  );
}
