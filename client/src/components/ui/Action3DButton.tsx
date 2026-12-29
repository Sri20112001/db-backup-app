import React from 'react';

interface Action3DButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  children: React.ReactNode;
}

// The primary action button.
const Action3DButton: React.FC<Action3DButtonProps> = ({ children, className = '', ...props }) => {
  return (
    <button
      className={`inline-flex items-center justify-center gap-2 cursor-pointer align-middle whitespace-nowrap
        text-[13px] font-semibold text-white dark:text-[#251a10] px-4 h-9 rounded-lg
        bg-primary hover:bg-primary/90 transition-colors
        disabled:opacity-50 disabled:cursor-not-allowed ${className}`}
      {...props}
    >
      {children}
    </button>
  );
};

export default Action3DButton;
