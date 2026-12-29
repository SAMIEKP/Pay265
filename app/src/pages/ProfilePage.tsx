import { useEffect, useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { apiRequest } from '../api/client'
import { clearSessionToken } from '../auth/session'
import { formatTambala } from '../formatAmount'

type Profile = { name: string; phone: string; verification_status: string; verification_attempts_remaining: number; daily_limit_tambala: number; transaction_limit_tambala: number }
export function ProfilePage() {
  const [profile,setProfile]=useState<Profile|null>(null); const [error,setError]=useState(false); const navigate=useNavigate()
  useEffect(()=>{let active=true;void apiRequest<Profile>('/me/profile').then((data)=>{if(active)setProfile(data)}).catch(()=>{if(active)setError(true)});return()=>{active=false}},[])
  const logout=async()=>{try{await apiRequest<void>('/auth/logout',{method:'POST'})}catch{/* Local logout must complete even if the API is unreachable. */}finally{clearSessionToken();navigate('/login',{replace:true})}}
  return <section className="profile-screen"><p className="home-eyebrow">ACCOUNT</p><h1 className="page-heading">Profile</h1>{error?<div className="home-message error-message" role="alert">Profile information is unavailable.</div>:!profile?<div className="history-loading" role="status">Loading profile...</div>:<><article className="profile-card"><div className="profile-row"><span>Name</span><strong>{profile.name}</strong></div><div className="profile-row"><span>Phone</span><strong>{profile.phone}</strong></div><div className="profile-row"><span>Verification</span><strong className={`status-badge ${profile.verification_status}`}>{profile.verification_status.replace('_',' ')}</strong></div><div className="profile-row"><span>Verification attempts left</span><strong>{profile.verification_attempts_remaining}</strong></div></article>{profile.verification_status==='needs_review'&&<div className="verification-limited" role="status"><strong>Verification is limited</strong><span>You have reached the verification attempt limit. Contact Pay265 support for help.</span></div>}<article className="profile-card profile-limits"><h2>Account limits</h2><div className="profile-row"><span>Per transaction</span><strong>{formatTambala(profile.transaction_limit_tambala)}</strong></div><div className="profile-row"><span>Per day</span><strong>{formatTambala(profile.daily_limit_tambala)}</strong></div></article></>}<button className="logout-button" onClick={()=>void logout()} type="button">Log out</button></section>
}
