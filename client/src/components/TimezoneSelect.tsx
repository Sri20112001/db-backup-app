import { timezoneOptions } from '@/utils/timezones'

interface Props {
  value: string
  onChange: (tz: string) => void
  className?: string
  disabled?: boolean
}

const TimezoneSelect = ({ value, onChange, className, disabled }: Props) => (
  <select
    value={value}
    disabled={disabled}
    onChange={(e) => onChange(e.target.value)}
    className={className}
    aria-label="Timezone"
  >
    {timezoneOptions(value).map((tz) => (
      <option key={tz} value={tz}>
        {tz}
      </option>
    ))}
  </select>
)

export default TimezoneSelect
