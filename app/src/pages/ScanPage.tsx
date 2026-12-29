import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { useNavigate } from 'react-router-dom'
import { ApiError, apiRequest } from '../api/client'

type ScannerControls = { stop: () => void }
export type ValidatedQR = {
  type: 'merchant' | 'personal'
  merchant_code?: string
  recipient_account_id?: string
  recipient_name: string
  city?: string
  amount_tambala: number
  reference?: string
}

export function ScanPage() {
  const videoRef = useRef<HTMLVideoElement>(null)
  const controlsRef = useRef<ScannerControls | null>(null)
  const [cameraAttempt, setCameraAttempt] = useState(0)
  const [cameraState, setCameraState] = useState<'starting' | 'scanning' | 'denied' | 'unavailable' | 'idle'>('starting')
  const [pastedText, setPastedText] = useState('')
  const [message, setMessage] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const navigate = useNavigate()

  const validateAndContinue = useCallback(async (untrustedText: string) => {
    const qrText = untrustedText.trim()
    if (!qrText) {
      setMessage('Scan a QR code or paste its text to continue.')
      return
    }
    controlsRef.current?.stop()
    controlsRef.current = null
    setCameraState('idle')
    setMessage('')
    setSubmitting(true)
    try {
      const validated = await apiRequest<ValidatedQR>('/qr/parse', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ qr_text: qrText }),
      })
      navigate('/confirm', { state: { validatedQR: validated } })
    } catch (error) {
      if (error instanceof ApiError && [400, 404, 409, 422].includes(error.status)) {
        setMessage('That QR code is invalid or the recipient is unavailable. Check the code and try again.')
      } else {
        setMessage('We could not validate that QR code. Check your connection and try again.')
      }
    } finally {
      setSubmitting(false)
    }
  }, [navigate])

  useEffect(() => {
    let cancelled = false
    if (!navigator.mediaDevices?.getUserMedia || !videoRef.current) {
      setCameraState('unavailable')
      return
    }
    setCameraState('starting')
    void import('@zxing/browser').then(({ BrowserQRCodeReader }) => {
      if (cancelled || !videoRef.current) return
      const reader = new BrowserQRCodeReader()
      return reader.decodeFromConstraints(
        { audio: false, video: { facingMode: { ideal: 'environment' } } },
        videoRef.current,
        (result, _error, controls) => {
          if (!result || cancelled) return
          cancelled = true
          controlsRef.current = controls
          controls.stop()
          setCameraState('idle')
          void validateAndContinue(result.getText())
        },
      ).then((controls) => {
        controlsRef.current = controls
        if (cancelled) controls.stop()
        else setCameraState('scanning')
      })
    }).catch((error: unknown) => {
      if (cancelled) return
      const errorName = error instanceof DOMException ? error.name : ''
      setCameraState(errorName === 'NotAllowedError' || errorName === 'PermissionDeniedError' ? 'denied' : 'unavailable')
    })

    return () => {
      cancelled = true
      controlsRef.current?.stop()
      controlsRef.current = null
    }
  }, [cameraAttempt, validateAndContinue])

  const submitPastedText = (event: FormEvent) => {
    event.preventDefault()
    void validateAndContinue(pastedText)
  }

  return (
    <section className="scan-screen" aria-labelledby="scan-title">
      <p className="home-eyebrow">PAY A MERCHANT</p>
      <h1 id="scan-title" className="page-heading">Scan to pay</h1>
      <p className="scan-description">Point your camera at a Pay265 QR code. We will validate it securely before showing payment details.</p>

      <div className="scanner-frame">
        <video aria-label="Camera preview for QR scanning" autoPlay muted playsInline ref={videoRef} />
        <div className="scanner-guide" aria-hidden="true"><span /></div>
        {cameraState === 'starting' && !submitting && <div className="scanner-overlay">Opening camera...</div>}
        {cameraState === 'denied' && <div className="scanner-overlay scanner-notice"><strong>Camera permission was denied</strong><span>Allow camera access in your browser settings, or paste the QR text below.</span></div>}
        {cameraState === 'unavailable' && <div className="scanner-overlay scanner-notice"><strong>Camera unavailable</strong><span>Use HTTPS or localhost for camera access, or paste the QR text below.</span></div>}
        {submitting && <div className="scanner-overlay">Validating QR with Pay265...</div>}
      </div>
      {cameraState !== 'scanning' && !submitting && (
        <button className="camera-retry" onClick={() => setCameraAttempt((attempt) => attempt + 1)} type="button">
          Try camera again
        </button>
      )}

      <div className="scan-divider"><span />or<span /></div>
      <form className="paste-qr-form" onSubmit={submitPastedText}>
        <label className="field-label" htmlFor="qr-text">Paste QR text</label>
        <textarea
          autoCapitalize="off"
          autoComplete="off"
          autoCorrect="off"
          className="qr-textarea"
          id="qr-text"
          onChange={(event) => setPastedText(event.target.value)}
          placeholder="Paste the text from a Pay265 QR code"
          spellCheck={false}
          value={pastedText}
        />
        {message && <p className="form-error" role="alert">{message}</p>}
        <button className="primary-button" disabled={submitting || !pastedText.trim()} type="submit">
          {submitting ? 'Validating...' : 'Validate QR code'}
        </button>
      </form>
      <p className="scan-trust-note">QR text is checked by Pay265. A code is never accepted based on its contents alone.</p>
    </section>
  )
}
