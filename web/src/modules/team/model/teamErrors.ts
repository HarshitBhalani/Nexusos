import { describeFormError } from '@/components/forms/formErrors';
import { toApiError } from '@/services/api';

/** Wording for team-management errors (server codes from the team module). */
export function describeTeamError(error: unknown): string {
  const apiError = toApiError(error);
  switch (apiError.code) {
    case 'ALREADY_MEMBER':
      return 'This person is already on your team.';
    case 'INVITATION_EXISTS':
      return 'This person already has a pending invitation. Resend it from the invitations list.';
    case 'PERMISSION_ESCALATION':
      return "You can't give access you don't have yourself. Choose roles within your own access.";
    case 'BRANCH_SCOPE':
      return 'You can only give access to branches you have access to.';
    case 'OWNER_ONLY':
      return 'Only an owner can do this.';
    case 'MEMBER_OUTRANKS_YOU':
      return "This person has access you don't have, so you can't manage them.";
    case 'CANNOT_CHANGE_OWN_ACCESS':
      return "You can't change your own access. Ask another admin.";
    case 'ACCOUNT_OWNER':
      return "This person owns the business account, so their access can't be changed.";
    case 'LAST_OWNER':
      return 'The business needs at least one active owner.';
    case 'RESEND_COOLDOWN':
      return 'The invitation was just sent. Wait a minute before sending it again.';
    case 'INVITATION_SEND_LIMIT':
      return 'This invitation was sent too many times. Revoke it and invite again.';
    case 'ROLE_LOCKED':
      return "Built-in roles can't be deleted, and the Owner role can't be changed.";
    case 'ROLE_IN_USE':
      return 'Take this role away from everyone who has it (and cancel pending invitations) first.';
    case 'ROLE_NAME_TAKEN':
      return 'Another role has this name.';
    default:
      return describeFormError(error);
  }
}
