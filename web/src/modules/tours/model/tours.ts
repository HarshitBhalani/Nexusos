import type { Workspace } from '@/constants/workspaces';
import { hasPermission } from '@/hooks/usePermission';
import type { MyPermissions } from '@/services/auth/schemas';

/**
 * Tour content (Phase 4E). Steps point at `data-tour` anchors in the app shell; a step whose
 * anchor isn't on screen (e.g. the business switcher for someone in one business) is skipped,
 * and steps about features the user's role can't use are left out.
 */

export type TourKey = 'management_basics' | 'workspace_basics';

/** Anchors placed in the app shell with `data-tour`. */
export type TourAnchor = 'nav' | 'workspace-switcher' | 'tenant-switcher' | 'user-menu';

export interface TourStepDefinition {
  /** Highlighted element; omitted steps show in the middle of the screen. */
  anchor?: TourAnchor;
  title: string;
  description: string;
  /** Only shown to people who hold this permission. */
  permission?: string;
}

export interface TourDefinition {
  key: TourKey;
  steps: readonly TourStepDefinition[];
}

const ACCOUNT_STEP: TourStepDefinition = {
  anchor: 'user-menu',
  title: 'Your account',
  description:
    "Change your password, see where you're signed in, take this tour again or sign out.",
};

export const TOURS: Readonly<Record<TourKey, TourDefinition>> = {
  management_basics: {
    key: 'management_basics',
    steps: [
      {
        title: 'Welcome to NexusOS',
        description:
          'A one-minute look around. You can leave at any time and take the tour again from your account menu.',
      },
      {
        anchor: 'nav',
        title: 'Your pages',
        description:
          'Everything in this workspace is in the sidebar. You only see the pages your role allows.',
      },
      {
        anchor: 'workspace-switcher',
        title: 'Workspaces',
        description:
          'Management is for running the business. Selling happens in the Retail or Bulk workspace; switch here.',
      },
      {
        anchor: 'tenant-switcher',
        title: 'Your businesses',
        description: 'You work in more than one business. Switch between them here.',
      },
      {
        title: 'Products and customers',
        description:
          'Add products under Catalogue and customers under Customers, or bring them in from a spreadsheet with Import & export.',
        permission: 'products.product.view',
      },
      {
        title: 'Your team',
        description:
          'Invite people and choose what they can do and in which branches under Settings → Team.',
        permission: 'team.member.view',
      },
      ACCOUNT_STEP,
    ],
  },
  workspace_basics: {
    key: 'workspace_basics',
    steps: [
      {
        title: 'Welcome to your workspace',
        description:
          'A quick look at where things are. You can take the tour again from your account menu.',
      },
      {
        anchor: 'nav',
        title: 'Your pages',
        description: 'The pages you can use here are in the sidebar.',
      },
      {
        anchor: 'workspace-switcher',
        title: 'Workspaces',
        description: 'Switch to another workspace your business uses here.',
      },
      ACCOUNT_STEP,
    ],
  },
};

export function tourKeyFor(workspace: Workspace): TourKey {
  return workspace === 'management' ? 'management_basics' : 'workspace_basics';
}

export function anchorSelector(anchor: TourAnchor): string {
  return `[data-tour="${anchor}"]`;
}

/** The anchor element, if it is on screen and has content. */
export function findAnchor(anchor: TourAnchor): HTMLElement | null {
  const element = document.querySelector<HTMLElement>(anchorSelector(anchor));
  return element !== null && element.childElementCount > 0 ? element : null;
}

/** Steps this user should see right now. */
export function stepsFor(
  tour: TourDefinition,
  permissions: MyPermissions | undefined,
  isPresent: (anchor: TourAnchor) => boolean,
): TourStepDefinition[] {
  return tour.steps.filter(
    (step) =>
      (step.permission === undefined || hasPermission(permissions, step.permission)) &&
      (step.anchor === undefined || isPresent(step.anchor)),
  );
}
