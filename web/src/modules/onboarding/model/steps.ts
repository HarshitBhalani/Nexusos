import type { OnboardingState, StepKey, StepStatus, WizardPosition } from '../api/onboardingApi';
import { isStepKey } from '../api/onboardingApi';

export interface StepInfo {
  title: string;
  /** One line shown under the step title and in the review. */
  summary: string;
}

/** Wording for each step; the order and the required flags come from the server. */
export const STEP_INFO: Readonly<Record<StepKey, StepInfo>> = {
  business_profile: {
    title: 'Business profile',
    summary: 'Your business name, where it is based and its time zone.',
  },
  entities_tax: {
    title: 'Legal entity & GST',
    summary: 'The legal registration you invoice under, with its GSTIN.',
  },
  branches: {
    title: 'Branches',
    summary: 'The shops, warehouses or offices you operate from.',
  },
  modules: {
    title: 'Workspaces',
    summary: 'Turn on counter sales, bulk orders, or both.',
  },
  products: {
    title: 'Products',
    summary: 'Add what you sell, one by one or from a spreadsheet.',
  },
  customers: {
    title: 'Customers',
    summary: 'Add the businesses and people you sell to.',
  },
  team: {
    title: 'Team',
    summary: 'Invite the people who work with you.',
  },
  preferences: {
    title: 'Preferences',
    summary: 'Date format and when your financial year starts.',
  },
};

export const STATUS_LABEL: Readonly<Record<StepStatus, string>> = {
  pending: 'To do',
  completed: 'Done',
  skipped: 'Skipped',
  action_required: 'Needs attention',
};

/** Where to resume: the server's current step, else the review. */
export function resumePosition(state: OnboardingState): WizardPosition {
  return isStepKey(state.current_step) ? state.current_step : 'review';
}

/** Steps the business must finish before launching that aren't done yet. */
export function blockingSteps(state: OnboardingState) {
  return state.steps.filter((step) => step.required && step.status !== 'completed');
}

/** The step after `key` in server order, or the review after the last one. */
export function nextPosition(state: OnboardingState, key: StepKey): WizardPosition {
  const index = state.steps.findIndex((step) => step.key === key);
  const next = state.steps[index + 1];
  return next !== undefined && isStepKey(next.key) ? next.key : 'review';
}

/** The step before `position`, or null at the first step. */
export function previousPosition(state: OnboardingState, position: WizardPosition): StepKey | null {
  const index =
    position === 'review'
      ? state.steps.length
      : state.steps.findIndex((step) => step.key === position);
  const previous = state.steps[index - 1];
  return previous !== undefined && isStepKey(previous.key) ? previous.key : null;
}

export const MONTHS = [
  'January',
  'February',
  'March',
  'April',
  'May',
  'June',
  'July',
  'August',
  'September',
  'October',
  'November',
  'December',
] as const;

/** Indian states and union territories, offered as suggestions (any text is accepted). */
export const INDIAN_STATES = [
  'Andaman and Nicobar Islands',
  'Andhra Pradesh',
  'Arunachal Pradesh',
  'Assam',
  'Bihar',
  'Chandigarh',
  'Chhattisgarh',
  'Dadra and Nagar Haveli and Daman and Diu',
  'Delhi',
  'Goa',
  'Gujarat',
  'Haryana',
  'Himachal Pradesh',
  'Jammu and Kashmir',
  'Jharkhand',
  'Karnataka',
  'Kerala',
  'Ladakh',
  'Lakshadweep',
  'Madhya Pradesh',
  'Maharashtra',
  'Manipur',
  'Meghalaya',
  'Mizoram',
  'Nagaland',
  'Odisha',
  'Puducherry',
  'Punjab',
  'Rajasthan',
  'Sikkim',
  'Tamil Nadu',
  'Telangana',
  'Tripura',
  'Uttar Pradesh',
  'Uttarakhand',
  'West Bengal',
] as const;
