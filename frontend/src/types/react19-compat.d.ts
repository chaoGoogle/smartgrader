import 'react';

declare module 'react' {
  interface HTMLAttributes<T> {
    inert?: boolean;
  }

  interface StyleHTMLAttributes<T> {
    href?: string;
    precedence?: string;
  }
}
