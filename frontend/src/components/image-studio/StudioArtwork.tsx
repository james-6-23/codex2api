import { useId } from 'react'

export type StudioScene =
  | 'landscape'
  | 'product'
  | 'architecture'
  | 'sticker'
  | 'toy'
  | 'icon'
  | 'poster'
  | 'anime'

// Decorative, local vector artwork for the studio's inspiration and curated starter cards.
export function StudioArtwork({ scene, className }: { scene: StudioScene; className?: string }) {
  const id = useId()
  return (
    <svg viewBox="0 0 240 280" fill="none" className={className} aria-hidden="true" focusable="false">
      <defs>
        <linearGradient id={`${id}-sky`} x1="120" y1="0" x2="120" y2="280" gradientUnits="userSpaceOnUse">
          <stop stopColor={scene === 'landscape' ? '#BDCFCA' : scene === 'product' ? '#ECE7DC' : '#EACCB3'} />
          <stop offset="1" stopColor={scene === 'landscape' ? '#F3E9CD' : scene === 'product' ? '#C9D1C2' : '#F6E8D6'} />
        </linearGradient>
        <linearGradient id={`${id}-object`} x1="85" y1="100" x2="170" y2="215" gradientUnits="userSpaceOnUse">
          <stop stopColor="#647C60" />
          <stop offset="0.5" stopColor="#A4AE83" />
          <stop offset="1" stopColor="#536A51" />
        </linearGradient>
        <linearGradient id={`${id}-arch`} x1="90" y1="90" x2="170" y2="220" gradientUnits="userSpaceOnUse">
          <stop stopColor="#705E55" />
          <stop offset="1" stopColor="#CDAE90" />
        </linearGradient>
        <linearGradient id={`${id}-sticker-bg`} x1="0" y1="0" x2="240" y2="280" gradientUnits="userSpaceOnUse">
          <stop stopColor="#FCE4DC" />
          <stop offset="1" stopColor="#F5D3E0" />
        </linearGradient>
        <linearGradient id={`${id}-toy-bg`} x1="0" y1="0" x2="240" y2="280" gradientUnits="userSpaceOnUse">
          <stop stopColor="#DDD7F0" />
          <stop offset="1" stopColor="#F0DCE6" />
        </linearGradient>
        <linearGradient id={`${id}-toy-body`} x1="80" y1="70" x2="165" y2="215" gradientUnits="userSpaceOnUse">
          <stop stopColor="#7F70C2" />
          <stop offset="0.55" stopColor="#B48CD6" />
          <stop offset="1" stopColor="#6255A1" />
        </linearGradient>
        <linearGradient id={`${id}-icon-bg`} x1="0" y1="0" x2="240" y2="280" gradientUnits="userSpaceOnUse">
          <stop stopColor="#DCE8F8" />
          <stop offset="1" stopColor="#CBE4EE" />
        </linearGradient>
        <linearGradient id={`${id}-icon-tile`} x1="62" y1="72" x2="178" y2="196" gradientUnits="userSpaceOnUse">
          <stop stopColor="#2B5AA8" />
          <stop offset="0.55" stopColor="#467BD1" />
          <stop offset="1" stopColor="#3DA6BE" />
        </linearGradient>
        <linearGradient id={`${id}-poster-bg`} x1="0" y1="0" x2="240" y2="280" gradientUnits="userSpaceOnUse">
          <stop stopColor="#F2DFC6" />
          <stop offset="1" stopColor="#E6C29C" />
        </linearGradient>
        <linearGradient id={`${id}-anime-sky`} x1="120" y1="0" x2="120" y2="280" gradientUnits="userSpaceOnUse">
          <stop stopColor="#6D8FE0" />
          <stop offset="0.58" stopColor="#A9C6F5" />
          <stop offset="1" stopColor="#F7D9D2" />
        </linearGradient>
      </defs>

      {scene === 'landscape' ? (
        <>
          <path fill={`url(#${id}-sky)`} d="M0 0h240v280H0z" />
          <circle cx="171" cy="75" r="29" fill="#F8F1D8" />
          <path d="M0 174 66 93 153 200 196 156 240 192v88H0Z" fill="#82988C" />
          <path d="m28 137 38-44 40 49-26-13-11 8-14-17Z" fill="#DCE1CE" />
          <path d="M0 203c41-35 75-46 123-21s62 17 117-22v120H0Z" fill="#536D61" />
          <path d="M0 218c66-13 92 12 145 3s70-36 95-29v88H0Z" fill="#314E44" />
          <path d="M133 188c-52 23 56 35 22 48s-70 11-61 44h45c-30-22 41-27 40-43s-74-25-46-49Z" fill="#CBDBCB" />
          <path d="M20 45h39M20 51h21" stroke="#536D61" strokeOpacity=".4" />
        </>
      ) : scene === 'product' ? (
        <>
          <path fill={`url(#${id}-sky)`} d="M0 0h240v280H0z" />
          <path d="M164 0h76v280H0v-29Z" fill="#FFF9EA" opacity=".5" />
          <ellipse cx="137" cy="226" rx="73" ry="11" fill="#718067" opacity=".15" />
          <path d="M43 227h151v53H43z" fill="#E9E6D9" />
          <path d="M43 227h151l-26-17H62z" fill="#F7F3E9" />
          <path d="M93 123h54l14 30v45c0 14-15 23-41 23s-41-9-41-23v-45Z" fill={`url(#${id}-object)`} />
          <ellipse cx="120" cy="123" rx="27" ry="7" fill="#51644D" />
          <ellipse cx="120" cy="123" rx="21" ry="4" fill="#303E32" />
          <path d="M119 125c3-29 0-53 14-90M123 87l-26-21M125 73l28-19M119 110l-32-17" stroke="#586F4D" strokeWidth="2" />
          <path d="M132 47c-11-20-3-30 5-31 6 13 5 21-5 31ZM128 73c6-21 22-30 32-25-3 15-14 26-32 25ZM114 83C91 83 82 72 84 60c15-2 25 8 30 23ZM119 110c-23 1-39-9-38-21 16-2 30 5 38 21Z" fill="#728866" />
          <path d="M92 151v42c0 9 5 14 12 16" stroke="#DEE0B9" strokeWidth="3" strokeLinecap="round" opacity=".35" />
        </>
      ) : scene === 'architecture' ? (
        <>
          <path fill={`url(#${id}-sky)`} d="M0 0h240v280H0z" />
          <path d="M0 0h47v280H0z" fill="#D3B598" />
          <path d="M47 0h193v230H47z" fill="#E9D3BA" />
          <path d="M81 222V108a48 48 0 0 1 96 0v114Z" fill="#F7E6CD" />
          <path d="M96 222V111a36 36 0 0 1 72 0v111Z" fill={`url(#${id}-arch)`} />
          <path d="M96 222V111a36 36 0 0 1 36-36v147Z" fill="#514E44" opacity=".45" />
          <path d="m177 222 63 42v16H70l26-58Z" fill="#FAEFDC" />
          <path d="M96 222h73l-13 10H86z" fill="#C4AB90" />
          <path d="M86 232h70v7H86z" fill="#A78F79" />
          <path d="M0 50 47 83v95L0 148Z" fill="#F7E6CD" opacity=".75" />
          <circle cx="201" cy="67" r="15" stroke="#B3977A" strokeWidth=".7" />
          <path d="M193 67h16M201 59v16" stroke="#B3977A" strokeWidth=".7" />
        </>
      ) : scene === 'sticker' ? (
        <>
          <path fill={`url(#${id}-sticker-bg)`} d="M0 0h240v280H0z" />
          <circle cx="48" cy="68" r="10" fill="#F8B4A0" opacity=".6" />
          <circle cx="196" cy="88" r="7" fill="#E88DA8" opacity=".55" />
          <circle cx="188" cy="204" r="12" fill="#F7C78D" opacity=".55" />
          {/* Die-cut white sticker backing */}
          <g transform="translate(120 142) rotate(-5)">
            <path
              d="M-54 -44 C-66 -70 -36 -80 -22 -56 C-8 -62 8 -62 22 -56 C36 -80 66 -70 54 -44 C70 -26 70 16 54 38 C36 60 -36 60 -54 38 C-70 16 -70 -26 -54 -44 Z"
              fill="#FFFFFF"
              stroke="#E9B8C2"
              strokeWidth="2"
            />
            <path d="M-38 -36 L-48 -62 L-20 -46 Z" fill="#E69A55" stroke="#533224" strokeWidth="3.5" strokeLinejoin="round" />
            <path d="M38 -36 L48 -62 L20 -46 Z" fill="#E69A55" stroke="#533224" strokeWidth="3.5" strokeLinejoin="round" />
            <ellipse cx="0" cy="-2" rx="46" ry="42" fill="#F0AA63" stroke="#533224" strokeWidth="3.5" />
            <ellipse cx="0" cy="14" rx="34" ry="24" fill="#FFF3E2" />
            <circle cx="-16" cy="-4" r="4.5" fill="#3D261C" />
            <circle cx="16" cy="-4" r="4.5" fill="#3D261C" />
            <ellipse cx="-26" cy="8" rx="7" ry="4" fill="#F49A9A" opacity=".75" />
            <ellipse cx="26" cy="8" rx="7" ry="4" fill="#F49A9A" opacity=".75" />
            <ellipse cx="0" cy="6" rx="5" ry="3.5" fill="#3D261C" />
            <path d="M-9 13 Q0 21 9 13" stroke="#3D261C" strokeWidth="3" strokeLinecap="round" fill="none" />
          </g>
        </>
      ) : scene === 'toy' ? (
        <>
          <path fill={`url(#${id}-toy-bg)`} d="M0 0h240v280H0z" />
          <ellipse cx="120" cy="218" rx="64" ry="12" fill="#6B5DA3" opacity=".18" />
          {/* Pedestal */}
          <rect x="64" y="206" width="112" height="16" rx="8" fill="#F6F3FA" />
          {/* Vinyl designer figure */}
          <rect x="90" y="148" width="60" height="58" rx="24" fill={`url(#${id}-toy-body)`} />
          <circle cx="120" cy="112" r="44" fill="#F7F5FC" />
          <circle cx="120" cy="112" r="34" fill="#2A2640" />
          <path d="M98 96 Q114 84 134 94" stroke="#A6C8FF" strokeWidth="4" strokeLinecap="round" opacity=".55" />
          <circle cx="109" cy="114" r="4" fill="#FFD685" />
          <circle cx="131" cy="114" r="4" fill="#FFD685" />
          <circle cx="80" cy="110" r="10" fill="#B48CD6" />
          <circle cx="160" cy="110" r="10" fill="#B48CD6" />
          <rect x="108" y="164" width="24" height="16" rx="6" fill="#F7F5FC" opacity=".88" />
          <circle cx="120" cy="172" r="4" fill="#F0947A" />
        </>
      ) : scene === 'icon' ? (
        <>
          <path fill={`url(#${id}-icon-bg)`} d="M0 0h240v280H0z" />
          {/* Subtle grid lines */}
          <path d="M60 0v280M120 0v280M180 0v280M0 80h240M0 140h240M0 200h240" stroke="#4D7FA8" strokeOpacity=".12" strokeWidth="1" />
          {/* App icon squircle */}
          <rect x="62" y="82" width="116" height="116" rx="28" fill={`url(#${id}-icon-tile)`} />
          <rect x="63" y="83" width="114" height="114" rx="27" stroke="#FFFFFF" strokeOpacity=".35" strokeWidth="1.5" />
          {/* Geometric emblem */}
          <circle cx="120" cy="140" r="30" fill="#FFFFFF" fillOpacity=".18" />
          <path d="M120 106 L146 140 L120 174 L94 140 Z" fill="#FFFFFF" />
          <circle cx="120" cy="140" r="10" fill="#3270BA" />
        </>
      ) : scene === 'poster' ? (
        <>
          <path fill={`url(#${id}-poster-bg)`} d="M0 0h240v280H0z" />
          <rect x="24" y="24" width="192" height="232" rx="6" fill="#FAF0E1" stroke="#B67652" strokeWidth="1.5" />
          <circle cx="120" cy="118" r="54" fill="#C9583E" />
          <path d="M40 162 Q120 112 200 162 L200 226 L40 226 Z" fill="#293545" />
          <path d="M40 184 Q120 144 200 184 L200 226 L40 226 Z" fill="#D7984F" opacity=".88" />
          <rect x="42" y="42" width="76" height="8" rx="4" fill="#293545" />
          <rect x="42" y="56" width="48" height="4" rx="2" fill="#8B5A3C" opacity=".65" />
          <circle cx="182" cy="48" r="8" fill="#D7984F" />
        </>
      ) : (
        /* anime */
        <>
          <path fill={`url(#${id}-anime-sky)`} d="M0 0h240v280H0z" />
          {/* Cumulus clouds */}
          <path d="M-10 170 Q24 128 62 146 Q92 108 138 134 Q174 114 212 144 Q236 136 250 162 L250 220 L-10 220 Z" fill="#FFFFFF" opacity=".88" />
          <path d="M20 182 Q64 156 112 174 Q162 148 220 176 L240 218 L0 218 Z" fill="#E8EEF9" opacity=".92" />
          {/* Distant ocean & horizon */}
          <rect x="0" y="198" width="240" height="82" fill="#5D7EC9" />
          <path d="M0 212h240M18 224h140M92 238h120" stroke="#D8E8FF" strokeWidth="2" strokeLinecap="round" opacity=".55" />
          {/* Sun & sparkle stars */}
          <circle cx="184" cy="68" r="22" fill="#FFF7DF" opacity=".92" />
          <path d="M56 62 L59 71 L68 74 L59 77 L56 86 L53 77 L44 74 L53 71 Z" fill="#FFFFFF" opacity=".9" />
          <circle cx="94" cy="52" r="3" fill="#FFFFFF" opacity=".8" />
        </>
      )}
    </svg>
  )
}
