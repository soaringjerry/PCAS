import { useEffect, useState } from 'react'
import { Link } from 'react-router'
import { ArrowUpRight, Layers, Store } from 'lucide-react'
import type { ShopsResponse } from '../domain/team'
import { api } from '../store/api'
import { useStore } from '../store/context'
import { RoleBadge } from './RoleBadge'

/** Area Manager & Project Shopkeeper directory — lets users walk into any
 *  workspace ("门店") and see deterministic 0-LLM Area health briefings. */
export function ShopDirectory() {
  const { state } = useStore()
  const [data, setData] = useState<ShopsResponse | null>(null)

  useEffect(() => {
    let alive = true
    api<ShopsResponse>('/v1/workspace/shops')
      .then((res) => {
        if (alive && Array.isArray(res?.areas)) setData(res)
      })
      .catch(() => {})
    return () => {
      alive = false
    }
  }, [state.revision, state.projects.length, state.tasks.length])

  if (!data || data.totalShops === 0) return null

  return (
    <section className="shop-directory" aria-label="区域与门店街">
      <div className="order-strip-head">
        <div className="order-strip-title">
          <Store size={15} />
          <span>区域经理与项目门店</span>
          <span className="muted" style={{ fontWeight: 400, fontSize: 12 }}>
            · {data.totalShops} 家门店，点击推门巡视
          </span>
        </div>
        <Link to="/library?tab=graph" className="order-strip-link">
          <Layers size={13} />
          <span>全景知识星图</span>
        </Link>
      </div>

      {data.areas.map((area) => (
        <div key={area.id} className="area-block">
          <div className="area-head">
            <div className="area-title-row">
              <span className="area-name">{area.name}</span>
              <span className={`health-pill ${area.health}`}>{area.healthLabel}</span>
              <RoleBadge role={area.manager} compact />
            </div>
            <span className="area-briefing">{area.briefing}</span>
          </div>

          <div className="shop-grid">
            {area.shops.map((shop) => (
              <Link key={shop.id} to={`/t/${shop.id}`} className="shop-card">
                <div className="shop-card-head">
                  <span className="shop-card-name">{shop.name}</span>
                  <span className={`health-pill ${shop.health}`}>{shop.healthLabel}</span>
                </div>
                <div className="shop-card-line">{shop.headline}</div>
                {shop.nextAction && (
                  <div className="shop-card-line" style={{ color: 'var(--blue)' }}>
                    下一步：{shop.nextAction}
                  </div>
                )}
                <div className="shop-card-meta">
                  <span>
                    {shop.shopkeeper.name}
                    {shop.openTasks > 0 ? ` · ${shop.openTasks} 项待办` : ''}
                    {shop.estimatedHours > 0 ? ` · ${shop.estimatedHours.toFixed(1)}h` : ''}
                  </span>
                  <ArrowUpRight size={13} />
                </div>
              </Link>
            ))}
          </div>
        </div>
      ))}
    </section>
  )
}
