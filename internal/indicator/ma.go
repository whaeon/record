package indicator

import "github.com/whaeon/record/internal/model"

const epsilon = 1e-9

// MAValueFrom returns the moving-average value at price given the prior-close
// base sum snapshot.
func MAValueFrom(windows map[int]model.MASnapshot, window int, price float64) (float64, bool) {
	if window < 1 || price <= 0 {
		return 0, false
	}
	snap, ok := windows[window]
	if !ok || snap.BaseSum < 0 {
		return 0, false
	}
	return (snap.BaseSum + price) / float64(window), true
}

func CloseVsMAPctFrom(windows map[int]model.MASnapshot, window int, price float64) (float64, bool) {
	ma, ok := MAValueFrom(windows, window, price)
	if !ok || ma == 0 {
		return 0, false
	}
	return (price - ma) / ma * 100, true
}

// MAVsPrevMAPctFrom returns ((today's N-day MA) - (previous day's complete
// N-day MA)) / prevMA * 100. Today's MA includes the current price and the
// prior N-1 closes; HasPrev guarantees the prior N closes are complete.
func MAVsPrevMAPctFrom(windows map[int]model.MASnapshot, window int, price float64) (float64, bool) {
	ma, ok := MAValueFrom(windows, window, price)
	if !ok {
		return 0, false
	}
	snap, ok := windows[window]
	if !ok || !snap.HasPrev || snap.PrevMA <= 0 {
		return 0, false
	}
	return (ma - snap.PrevMA) / snap.PrevMA * 100, true
}

func MAComparePctFrom(windows map[int]model.MASnapshot, short, long int, price float64) (float64, bool) {
	mShort, ok1 := MAValueFrom(windows, short, price)
	mLong, ok2 := MAValueFrom(windows, long, price)
	if !ok1 || !ok2 || mLong == 0 {
		return 0, false
	}
	return (mShort - mLong) / mLong * 100, true
}

func PriceCrossMAFrom(windows map[int]model.MASnapshot, window int, price, prevClose float64, up bool) (bool, bool) {
	ma, ok := MAValueFrom(windows, window, price)
	snap, snapOK := windows[window]
	if !ok || !snapOK || !snap.HasPrev || prevClose <= 0 {
		return false, false
	}
	if up {
		return price > ma+epsilon && prevClose <= snap.PrevMA+epsilon, true
	}
	return price < ma-epsilon && prevClose >= snap.PrevMA-epsilon, true
}

func MACrossFrom(windows map[int]model.MASnapshot, short, long int, price float64, up bool) (bool, bool) {
	mShort, ok1 := MAValueFrom(windows, short, price)
	mLong, ok2 := MAValueFrom(windows, long, price)
	sShort, ok3 := windows[short]
	sLong, ok4 := windows[long]
	if !ok1 || !ok2 || !ok3 || !ok4 || !sShort.HasPrev || !sLong.HasPrev {
		return false, false
	}
	if up {
		return mShort > mLong+epsilon && sShort.PrevMA <= sLong.PrevMA+epsilon, true
	}
	return mShort < mLong-epsilon && sShort.PrevMA >= sLong.PrevMA-epsilon, true
}
