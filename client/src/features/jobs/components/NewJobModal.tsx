import Modal from '@/components/ui/modal/Modal'
import JobWizard from './JobWizard'

interface Props {
  onClose: () => void
  onSaved: () => void
}

const NewJobModal = ({ onClose, onSaved }: Props) => {
  return (
    // A stray click or Escape must not throw away a half-filled wizard.
    <Modal isOpen onClose={onClose} title="Create Backup Job" size="3xl" closeOnBackdrop={false} closeOnEscape={false}>
      <JobWizard onClose={onClose} onSaved={onSaved} />
    </Modal>
  )
}

export default NewJobModal
