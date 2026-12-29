interface NeoToggleProps {
  checked: boolean
  onChange: (checked: boolean) => void
  id?: string
}

const NeoToggle = ({ checked, onChange, id = 'neo-toggle' }: NeoToggleProps) => (
  <label htmlFor={id} className="relative inline-flex items-center cursor-pointer shrink-0">
    <input
      id={id}
      type="checkbox"
      checked={checked}
      onChange={(e) => onChange(e.target.checked)}
      className="sr-only peer"
    />
    <span className="w-9 h-5 rounded-full bg-outline transition-colors peer-checked:bg-primary peer-focus-visible:ring-2 peer-focus-visible:ring-primary peer-focus-visible:ring-offset-2 peer-focus-visible:ring-offset-surface after:content-[''] after:absolute after:top-1/2 after:left-[2px] after:-translate-y-1/2 after:w-4 after:h-4 after:rounded-full after:bg-white after:transition-transform peer-checked:after:translate-x-4" />
  </label>
)

export default NeoToggle
