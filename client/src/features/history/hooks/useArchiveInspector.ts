import { useState } from 'react'
import {
  inspectFileHeader,
  calculateStreamingChecksum,
  type InspectionResult,
} from '@/services/wasmInspector'
import { useUIStore } from '@/store/uiStore'

export function useArchiveInspector(expectedChecksum?: string) {
  const { addToast } = useUIStore()
  const [file, setFile] = useState<File | null>(null)
  const [isAnalyzing, setIsAnalyzing] = useState(false)
  const [inspection, setInspection] = useState<InspectionResult | null>(null)
  const [isHashing, setIsHashing] = useState(false)
  const [hashProgress, setHashProgress] = useState<number | null>(null)
  const [calculatedHash, setCalculatedHash] = useState<string | null>(null)
  const [targetChecksum, setTargetChecksum] = useState(expectedChecksum ?? '')
  const [searchTerm, setSearchTerm] = useState('')
  const [copiedHash, setCopiedHash] = useState(false)

  const handleFileChange = async (selectedFile: File) => {
    setFile(selectedFile)
    setInspection(null)
    setCalculatedHash(null)
    setHashProgress(null)
    setIsAnalyzing(true)

    try {
      const result = await inspectFileHeader(selectedFile)
      setInspection(result)
    } catch (err) {
      setInspection({
        format: 'Unknown / Error',
        header_valid: false,
        metadata: {},
        tables: [],
        error: err instanceof Error ? err.message : 'Failed to parse archive header',
      })
    } finally {
      setIsAnalyzing(false)
    }
  }

  const handleComputeChecksum = async () => {
    if (!file) return
    setIsHashing(true)
    setHashProgress(0)

    try {
      const hash = await calculateStreamingChecksum(file, (pct) => {
        setHashProgress(pct)
      })
      setCalculatedHash(hash)
    } catch (err) {
      addToast('error', err instanceof Error ? err.message : 'Hashing failed')
    } finally {
      setIsHashing(false)
    }
  }

  const handleCopyHash = () => {
    if (!calculatedHash) return
    navigator.clipboard.writeText(calculatedHash)
    setCopiedHash(true)
    setTimeout(() => setCopiedHash(false), 2000)
  }

  const resetFile = () => {
    setFile(null)
    setInspection(null)
    setCalculatedHash(null)
    setHashProgress(null)
  }

  const filteredTables =
    inspection?.tables.filter((t) =>
      `${t.schema}.${t.name}`.toLowerCase().includes(searchTerm.toLowerCase()),
    ) ?? []

  const isChecksumMatch =
    calculatedHash && targetChecksum.trim()
      ? calculatedHash.toLowerCase() === targetChecksum.trim().toLowerCase()
      : null

  return {
    file,
    isAnalyzing,
    inspection,
    isHashing,
    hashProgress,
    calculatedHash,
    targetChecksum,
    setTargetChecksum,
    searchTerm,
    setSearchTerm,
    copiedHash,
    filteredTables,
    isChecksumMatch,
    handleFileChange,
    handleComputeChecksum,
    handleCopyHash,
    resetFile,
  }
}
