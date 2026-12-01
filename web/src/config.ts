// Public builds expose on-demand analysis without operator-only controls.
export const publicDemo = () => import.meta.env.VITE_PUBLIC_DEMO === "true";
