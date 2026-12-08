import { useMutation } from '@tanstack/react-query';
import { createContext, useContext } from 'react';
import {
  onboardingApi,
  type OnboardingState,
  type OnboardingStep,
  type StepKey,
  type WizardPosition,
} from '../api/onboardingApi';

export interface WizardContextValue {
  state: OnboardingState;
  tenantSlug: string;
  /** Show a step (or the review). */
  go: (position: WizardPosition) => void;
  /** Store the server's new state and move past `from`. */
  advance: (state: OnboardingState, from: StepKey) => void;
}

export const WizardContext = createContext<WizardContextValue | null>(null);

export function useWizard(): WizardContextValue {
  const value = useContext(WizardContext);
  if (value === null) {
    throw new Error('useWizard must be used inside the onboarding wizard');
  }
  return value;
}

/** The server's view of one step. */
export function useStep(key: StepKey): OnboardingStep | undefined {
  return useWizard().state.steps.find((step) => step.key === key);
}

/** Complete and skip for a step; both move the wizard on when they succeed. */
export function useStepActions(key: StepKey) {
  const { advance } = useWizard();
  const complete = useMutation({
    mutationFn: () => onboardingApi.complete(key),
    onSuccess: (state) => {
      advance(state, key);
    },
  });
  const skip = useMutation({
    mutationFn: () => onboardingApi.skip(key),
    onSuccess: (state) => {
      advance(state, key);
    },
  });
  return { complete, skip };
}
