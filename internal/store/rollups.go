package store

import (
	"context"
	"database/sql"
	"math"

	"github.com/bb82dabn/blackbox/internal/model"
)

// Rollup resolutions kept in metric_rollups.
var rollupResolutions = []int64{5, 60, 900, 3600}

type metricPoint struct {
	Metric string
	Entity string
	Value  float64
	TS     int64
}

const rollupUpsertSQL = `
INSERT INTO metric_rollups(host_id, metric, resolution_sec, entity, bucket_ts, count, sum, min, max, last, last_ts, synthetic)
VALUES (?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?, ?)
ON CONFLICT(host_id, metric, resolution_sec, entity, bucket_ts) DO UPDATE SET
  count = count + 1,
  sum = sum + excluded.sum,
  min = MIN(min, excluded.min),
  max = MAX(max, excluded.max),
  last = CASE WHEN excluded.last_ts >= last_ts THEN excluded.last ELSE last END,
  last_ts = CASE WHEN excluded.last_ts >= last_ts THEN excluded.last_ts ELSE last_ts END`

func rollupPut(ctx context.Context, tx *sql.Tx, hostID string, pts []metricPoint, synthetic bool) error {
	if len(pts) == 0 {
		return nil
	}
	stmt, err := tx.PrepareContext(ctx, rollupUpsertSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()
	syn := boolInt(synthetic)
	for _, p := range pts {
		if math.IsNaN(p.Value) || math.IsInf(p.Value, 0) {
			continue
		}
		for _, res := range rollupResolutions {
			bucket := p.TS - (p.TS % (res * 1000))
			if _, err := stmt.ExecContext(ctx, hostID, p.Metric, res, p.Entity, bucket, p.Value, p.Value, p.Value, p.Value, p.TS, syn); err != nil {
				return err
			}
		}
	}
	return nil
}

func rollupHostSampleTx(ctx context.Context, tx *sql.Tx, hostID string, s *model.HostSample) error {
	memPct := 0.0
	if s.MemTotal > 0 {
		memPct = 100 * float64(s.MemTotal-s.MemAvailable) / float64(s.MemTotal)
	}
	swapPct := 0.0
	if s.SwapTotal > 0 {
		swapPct = 100 * float64(s.SwapTotal-s.SwapFree) / float64(s.SwapTotal)
	}
	pts := []metricPoint{
		{"cpu_pct", "", s.CPUPct, s.TS},
		{"cpu_user", "", s.CPUUser, s.TS},
		{"cpu_system", "", s.CPUSystem, s.TS},
		{"cpu_iowait", "", s.CPUIOWait, s.TS},
		{"cpu_steal", "", s.CPUSteal, s.TS},
		{"load1", "", s.Load1, s.TS},
		{"load5", "", s.Load5, s.TS},
		{"load15", "", s.Load15, s.TS},
		{"mem_used_pct", "", memPct, s.TS},
		{"mem_available_bytes", "", float64(s.MemAvailable), s.TS},
		{"swap_used_pct", "", swapPct, s.TS},
		{"pressure_cpu", "", s.PressureCPU, s.TS},
		{"pressure_mem", "", s.PressureMem, s.TS},
		{"pressure_io", "", s.PressureIO, s.TS},
		{"disk_read_bps", "", s.DiskReadBps, s.TS},
		{"disk_write_bps", "", s.DiskWriteBps, s.TS},
		{"disk_iops", "", s.DiskIOPS, s.TS},
		{"disk_latency_ms", "", s.DiskLatencyMs, s.TS},
		{"net_rx_bps", "", s.NetRxBps, s.TS},
		{"net_tx_bps", "", s.NetTxBps, s.TS},
		{"disk_used_pct", "", s.DiskUsedPct, s.TS},
		{"disk_free_bytes", "", float64(s.DiskFree), s.TS},
		{"proc_count", "", float64(s.ProcCount), s.TS},
		{"conntrack", "", float64(s.Conntrack), s.TS},
	}
	if s.TempC != nil {
		pts = append(pts, metricPoint{"temp_c", "", *s.TempC, s.TS})
	}
	return rollupPut(ctx, tx, hostID, pts, s.Synthetic)
}

func rollupFSMountTx(ctx context.Context, tx *sql.Tx, hostID string, fs *model.FSSample) error {
	return rollupPut(ctx, tx, hostID, []metricPoint{
		{"fs_used_pct", fs.Mount, fs.UsedPct, fs.TS},
		{"fs_free_bytes", fs.Mount, float64(fs.FreeBytes), fs.TS},
		{"fs_used_bytes", fs.Mount, float64(fs.UsedBytes), fs.TS},
		{"fs_total_bytes", fs.Mount, float64(fs.TotalBytes), fs.TS},
	}, fs.Synthetic)
}

func rollupNetTx(ctx context.Context, tx *sql.Tx, hostID string, n *model.NetSample) error {
	return rollupPut(ctx, tx, hostID, []metricPoint{
		{"net_if_rx_bps", n.Interface, n.RxBps, n.TS},
		{"net_if_tx_bps", n.Interface, n.TxBps, n.TS},
	}, false)
}

func rollupContainerTx(ctx context.Context, tx *sql.Tx, hostID string, c *model.ContainerSnapshot) error {
	return rollupPut(ctx, tx, hostID, []metricPoint{
		{"container_cpu_pct", c.ContainerID, c.CPUPct, c.TS},
		{"container_mem_bytes", c.ContainerID, float64(c.MemBytes), c.TS},
	}, c.Synthetic)
}
