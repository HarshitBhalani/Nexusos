/** Guided tours (Phase 4E): what the app shell and dashboard use. */
export { toursApi, toursQueryKey, type TourState, type TourStatus } from './api/toursApi';
export { TourHost } from './components/TourHost';
export { WelcomeCard } from './components/WelcomeCard';
export { useTourStore } from './model/tourStore';
export { availableRoleTours, ROLE_TOURS, TOURS, tourKeyFor, type TourKey } from './model/tours';
