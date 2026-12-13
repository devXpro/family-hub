/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** "1" only in the public demo build (`vite build --mode demo`); undefined everywhere else, so its code drops out of other builds. */
  readonly VITE_FH_DEMO?: string
}
