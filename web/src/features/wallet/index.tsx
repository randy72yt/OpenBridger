/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { useQuery } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { Gift, Lock, Sparkles } from "lucide-react";
import { useState, useEffect, useCallback, useMemo, useRef } from "react";
import { useTranslation } from "react-i18next";

import { SectionPageLayout } from "@/components/layout";
import { Button } from "@/components/ui/button";
import { getCheckinStatus } from "@/features/profile/api";
import { useStatus } from "@/hooks/use-status";
import { useSystemConfig } from "@/hooks/use-system-config";
import { getSelf } from "@/lib/api";

import { AffiliateRewardsCard } from "./components/affiliate-rewards-card";
import { BillingHistoryDialog } from "./components/dialogs/billing-history-dialog";
import { AffWithdrawalDialog } from "./components/dialogs/aff-withdrawal-dialog";
import { CreemConfirmDialog } from "./components/dialogs/creem-confirm-dialog";
import { EnterpriseBonusDialog } from "./components/dialogs/enterprise-bonus-dialog";
import { PaymentConfirmDialog } from "./components/dialogs/payment-confirm-dialog";
import { TransferDialog } from "./components/dialogs/transfer-dialog";
import { RechargeFormCard } from "./components/recharge-form-card";
import { SubscriptionPlansCard } from "./components/subscription-plans-card";
import { WalletStatsCard } from "./components/wallet-stats-card";
import { DEFAULT_DISCOUNT_RATE, PAYMENT_TYPES } from "./constants";
import {
  useTopupInfo,
  usePayment,
  useAffiliate,
  useRedemption,
  useCreemPayment,
  useWaffoPayment,
  useWaffoPancakePayment,
} from "./hooks";
import {
  getDefaultPaymentType,
  getMinTopupAmount,
  dispatchSelectedPayment,
} from "./lib";
import type {
  UserWalletData,
  PaymentMethod,
  PresetAmount,
  CreemProduct,
  WaffoPayMethod,
} from "./types";

interface WalletProps {
  initialShowHistory?: boolean;
}

export function Wallet(props: WalletProps) {
  const { t } = useTranslation();
  const [user, setUser] = useState<UserWalletData | null>(null);
  const [userLoading, setUserLoading] = useState(true);
  const [topupAmount, setTopupAmount] = useState(0);
  const [selectedPreset, setSelectedPreset] = useState<number | null>(null);
  const [selectedPaymentMethod, setSelectedPaymentMethod] =
    useState<PaymentMethod>();
  const [selectedWaffoMethodIndex, setSelectedWaffoMethodIndex] = useState<
    number | null
  >(null);
  const [paymentLoading, setPaymentLoading] = useState<string | null>(null);
  const [confirmDialogOpen, setConfirmDialogOpen] = useState(false);
  const [transferDialogOpen, setTransferDialogOpen] = useState(false);
  const [withdrawDialogOpen, setWithdrawDialogOpen] = useState(false);
  const [billingDialogOpen, setBillingDialogOpen] = useState(false);
  const [redemptionCode, setRedemptionCode] = useState("");
  const [creemDialogOpen, setCreemDialogOpen] = useState(false);
  const [enterpriseBonusOpen, setEnterpriseBonusOpen] = useState(false);
  const [selectedCreemProduct, setSelectedCreemProduct] =
    useState<CreemProduct | null>(null);

  const { status } = useStatus();
  const { currency } = useSystemConfig();
  const { topupInfo, presetAmounts, loading: topupLoading } = useTopupInfo();

  const statusRecord = status as Record<string, unknown> | null;
  const isPartnerSubsite = Boolean(
    statusRecord?.virtual_subsite || statusRecord?.agent_site_mode,
  );
  const checkinEnabled =
    Boolean(statusRecord?.checkin_enabled) && !isPartnerSubsite;

  const currentMonthStr = useMemo(() => {
    const now = new Date();
    return `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, "0")}`;
  }, []);

  const { data: checkinInfo } = useQuery({
    queryKey: ["checkin-status", currentMonthStr],
    queryFn: async () => {
      const res = await getCheckinStatus(currentMonthStr);
      return res.success ? res.data : null;
    },
    enabled: checkinEnabled,
    staleTime: 30000,
  });

  const featuredPresetValue = useMemo(() => {
    const anchor = presetAmounts.find(
      (item) => item.value >= 95 && item.value <= 130,
    );
    if (anchor) return anchor.value;
    if (presetAmounts.length >= 2) return presetAmounts[1].value;
    return presetAmounts[0]?.value ?? null;
  }, [presetAmounts]);

  // Calculate effective exchange rate - when display type is USD, use rate of 1
  const effectiveUsdExchangeRate = useMemo(() => {
    return currency?.quotaDisplayType === "USD"
      ? 1
      : currency?.usdExchangeRate || 1;
  }, [currency?.quotaDisplayType, currency?.usdExchangeRate]);
  const {
    amount: paymentAmount,
    calculating,
    processing,
    calculatePaymentAmount,
    processPayment,
  } = usePayment();
  const {
    affiliateLink,
    loading: affiliateLoading,
    transferQuota,
    transferring,
  } = useAffiliate();
  const { redeeming, redeemCode } = useRedemption();
  const { processing: creemProcessing, processCreemPayment } =
    useCreemPayment();
  const { processing: waffoProcessing, processWaffoPayment } =
    useWaffoPayment();
  const { processing: pancakeProcessing, processWaffoPancakePayment } =
    useWaffoPancakePayment();

  // Fetch and refresh user data
  const fetchUser = useCallback(async () => {
    try {
      setUserLoading(true);
      const response = await getSelf();
      if (response.success && response.data) {
        setUser(response.data as UserWalletData);
      }
    } catch (error) {
      // eslint-disable-next-line no-console
      console.error("Failed to fetch user data:", error);
    } finally {
      setUserLoading(false);
    }
  }, []);

  useEffect(() => {
    fetchUser();
  }, [fetchUser]);

  useEffect(() => {
    if (props.initialShowHistory) {
      setBillingDialogOpen(true);
      window.history.replaceState({}, "", window.location.pathname);
    }
  }, [props.initialShowHistory]);

  // Initialize topup amount to featured anchor preset (instead of lowest minTopup)
  const topupAmountInitializedRef = useRef(false);
  useEffect(() => {
    if (topupInfo && !topupAmountInitializedRef.current) {
      topupAmountInitializedRef.current = true;
      const minTopup = getMinTopupAmount(topupInfo);
      const initialAmount =
        featuredPresetValue && featuredPresetValue >= minTopup
          ? featuredPresetValue
          : minTopup;
      setTopupAmount(initialAmount);
      if (featuredPresetValue && initialAmount === featuredPresetValue) {
        setSelectedPreset(featuredPresetValue);
      }

      const defaultPaymentType = getDefaultPaymentType(topupInfo);
      calculatePaymentAmount(initialAmount, defaultPaymentType);
    }
  }, [topupInfo, featuredPresetValue, calculatePaymentAmount]);

  // Get current payment type (selected or default)
  const getCurrentPaymentType = useCallback(() => {
    return selectedPaymentMethod?.type || getDefaultPaymentType(topupInfo);
  }, [selectedPaymentMethod, topupInfo]);

  // Handle preset selection
  const handleSelectPreset = (preset: PresetAmount) => {
    setTopupAmount(preset.value);
    setSelectedPreset(preset.value);
    calculatePaymentAmount(preset.value, getCurrentPaymentType());
  };

  // Handle topup amount change
  const handleTopupAmountChange = (amount: number) => {
    setTopupAmount(amount);
    setSelectedPreset(null);
    calculatePaymentAmount(amount, getCurrentPaymentType());
  };

  // Handle payment method selection
  const handlePaymentMethodSelect = async (method: PaymentMethod) => {
    setSelectedPaymentMethod(method);
    setSelectedWaffoMethodIndex(null);
    setPaymentLoading(method.type);

    try {
      // Validate minimum topup
      const minTopup = getMinTopupAmount(topupInfo);
      if (topupAmount < minTopup) {
        return;
      }

      // Calculate payment amount and show confirmation dialog
      await calculatePaymentAmount(topupAmount, method.type);
      setConfirmDialogOpen(true);
    } finally {
      setPaymentLoading(null);
    }
  };

  // Handle payment confirmation
  const handlePaymentConfirm = async () => {
    if (!selectedPaymentMethod) return;

    const success = await dispatchSelectedPayment(
      selectedPaymentMethod,
      topupAmount,
      selectedWaffoMethodIndex,
      {
        regular: processPayment,
        waffo: processWaffoPayment,
        waffoPancake: processWaffoPancakePayment,
      },
    );

    if (success) {
      setConfirmDialogOpen(false);
      await fetchUser();
    }
  };

  // Handle redemption
  const handleRedeem = async () => {
    if (!redemptionCode) return;

    const success = await redeemCode(redemptionCode);
    if (success) {
      setRedemptionCode("");
      await fetchUser();
    }
  };

  // Handle transfer
  const handleTransfer = async (amount: number) => {
    const success = await transferQuota(amount);
    if (success) {
      await fetchUser();
    }
    return success;
  };

  // Handle Creem product selection
  const handleCreemProductSelect = (product: CreemProduct) => {
    setSelectedCreemProduct(product);
    setCreemDialogOpen(true);
  };

  // Handle Creem payment confirmation
  const handleCreemConfirm = async () => {
    if (!selectedCreemProduct) return;

    const success = await processCreemPayment(selectedCreemProduct.productId);
    if (success) {
      setCreemDialogOpen(false);
      setSelectedCreemProduct(null);
      await fetchUser();
    }
  };

  const handleWaffoMethodSelect = async (
    method: WaffoPayMethod,
    index: number,
  ) => {
    const loadingKey = `waffo-${index}`;
    setSelectedPaymentMethod({
      name: method.name,
      type: PAYMENT_TYPES.WAFFO,
      icon: method.icon,
    });
    setSelectedWaffoMethodIndex(index);
    setPaymentLoading(loadingKey);

    try {
      await calculatePaymentAmount(topupAmount, PAYMENT_TYPES.WAFFO);
      setConfirmDialogOpen(true);
    } finally {
      setPaymentLoading(null);
    }
  };

  // 确认弹窗展示「用户看到的那个面额」：CNY 展示下 topupAmount 本身就是元，
  // 只有 USD 展示时才需要按汇率换成展示货币，否则 ¥10 会显示成 ¥72。
  const topupAmountDisplay = useMemo(() => {
    if (currency?.quotaDisplayType === "CNY") return topupAmount;
    return topupAmount * effectiveUsdExchangeRate;
  }, [currency?.quotaDisplayType, topupAmount, effectiveUsdExchangeRate]);

  // Get discount rate for current topup amount
  const getDiscountRate = useCallback(() => {
    return topupInfo?.discount?.[topupAmount] || DEFAULT_DISCOUNT_RATE;
  }, [topupInfo, topupAmount]);

  let blindBoxBannerText = t(
    "Daily Credit Blind Box unlocked! Claim your daily random credit reward now.",
  );
  if (checkinInfo?.require_paid && checkinInfo?.unlocked === false) {
    blindBoxBannerText = t(
      "Daily Credit Blind Box: Complete any first order (from ¥9.9 Starter Pack) to permanently unlock daily random credit rewards!",
    );
  } else if (checkinInfo?.stats?.checked_in_today) {
    blindBoxBannerText = t(
      "Daily Credit Blind Box claimed today — come back tomorrow for more free credits!",
    );
  }

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t("Wallet")}</SectionPageLayout.Title>
        <SectionPageLayout.Content>
          <div className="mx-auto flex w-full max-w-7xl flex-col gap-4 sm:gap-5">
            <WalletStatsCard user={user} loading={userLoading} />

            {checkinEnabled && checkinInfo && (
              <div className="flex flex-col justify-between gap-2.5 rounded-xl border border-amber-500/30 bg-amber-500/[0.04] px-4 py-3 sm:flex-row sm:items-center">
                <div className="flex items-center gap-2.5 text-xs sm:text-sm">
                  <Gift
                    className="h-4 w-4 shrink-0 text-amber-600 dark:text-amber-400"
                    aria-hidden="true"
                  />
                  <span>{blindBoxBannerText}</span>
                </div>
                {checkinInfo.require_paid && checkinInfo.unlocked === false ? (
                  <Button
                    size="sm"
                    variant="outline"
                    className="w-full shrink-0 gap-1.5 sm:w-auto"
                    onClick={() => {
                      document
                        .querySelector("#wallet-subscriptions")
                        ?.scrollIntoView({ behavior: "smooth" });
                    }}
                  >
                    <Lock className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("Unlock Now")}
                  </Button>
                ) : (
                  <Button
                    size="sm"
                    variant={
                      checkinInfo.stats?.checked_in_today ? "outline" : "default"
                    }
                    render={<Link to="/profile" />}
                    className="w-full shrink-0 gap-1.5 sm:w-auto"
                  >
                    <Sparkles className="h-3.5 w-3.5" aria-hidden="true" />
                    {checkinInfo.stats?.checked_in_today
                      ? t("View Calendar")
                      : t("Open Blind Box")}
                  </Button>
                )}
              </div>
            )}

            <div className="grid gap-4">
              <div id="wallet-subscriptions" className="scroll-mt-4">
                <SubscriptionPlansCard
                  topupInfo={topupInfo}
                  userQuota={user?.quota}
                  onPurchaseSuccess={fetchUser}
                />
              </div>

              <div id="wallet-add-funds" className="scroll-mt-4">
                <RechargeFormCard
                  topupInfo={topupInfo}
                  presetAmounts={presetAmounts}
                  selectedPreset={selectedPreset}
                  onSelectPreset={handleSelectPreset}
                  topupAmount={topupAmount}
                  onTopupAmountChange={handleTopupAmountChange}
                  paymentAmount={paymentAmount}
                  calculating={calculating}
                  onPaymentMethodSelect={handlePaymentMethodSelect}
                  paymentLoading={paymentLoading}
                  redemptionCode={redemptionCode}
                  onRedemptionCodeChange={setRedemptionCode}
                  onRedeem={handleRedeem}
                  redeeming={redeeming}
                  topupLink={topupInfo?.topup_link}
                  loading={topupLoading}
                  priceRatio={(status?.price as number) || 1}
                  usdExchangeRate={effectiveUsdExchangeRate}
                  onOpenBilling={() => setBillingDialogOpen(true)}
                  creemProducts={topupInfo?.creem_products}
                  enableCreemTopup={topupInfo?.enable_creem_topup}
                  onCreemProductSelect={handleCreemProductSelect}
                  enableWaffoTopup={topupInfo?.enable_waffo_topup}
                  waffoPayMethods={topupInfo?.waffo_pay_methods}
                  waffoMinTopup={topupInfo?.waffo_min_topup}
                  onWaffoMethodSelect={handleWaffoMethodSelect}
                  enableWaffoPancakeTopup={
                    topupInfo?.enable_waffo_pancake_topup
                  }
                  featuredPresetValue={featuredPresetValue}
                  onOpenEnterpriseBonus={
                    isPartnerSubsite
                      ? undefined
                      : () => setEnterpriseBonusOpen(true)
                  }
                />
              </div>
            </div>

            <AffiliateRewardsCard
              user={user}
              affiliateLink={affiliateLink}
              onTransfer={() => setTransferDialogOpen(true)}
              onOpenWithdraw={
                (status as Record<string, unknown> | undefined)?.agent_site_mode
                  ? undefined
                  : () => setWithdrawDialogOpen(true)
              }
              complianceConfirmed={
                topupInfo?.payment_compliance_confirmed !== false
              }
              loading={affiliateLoading}
            />
          </div>
        </SectionPageLayout.Content>
      </SectionPageLayout>

      <PaymentConfirmDialog
        open={confirmDialogOpen}
        onOpenChange={setConfirmDialogOpen}
        onConfirm={handlePaymentConfirm}
        displayTopupAmount={topupAmountDisplay}
        paymentAmount={paymentAmount}
        paymentMethod={selectedPaymentMethod}
        calculating={calculating}
        processing={processing || waffoProcessing || pancakeProcessing}
        discountRate={getDiscountRate()}
      />

      <TransferDialog
        open={transferDialogOpen}
        onOpenChange={setTransferDialogOpen}
        onConfirm={handleTransfer}
        availableQuota={user?.aff_quota ?? 0}
        transferring={transferring}
      />

      <AffWithdrawalDialog
        open={withdrawDialogOpen}
        onOpenChange={setWithdrawDialogOpen}
        onSuccessRefresh={fetchUser}
      />

      <BillingHistoryDialog
        open={billingDialogOpen}
        onOpenChange={setBillingDialogOpen}
      />

      <CreemConfirmDialog
        open={creemDialogOpen}
        onOpenChange={setCreemDialogOpen}
        onConfirm={handleCreemConfirm}
        product={selectedCreemProduct}
        processing={creemProcessing}
      />

      <EnterpriseBonusDialog
        open={enterpriseBonusOpen}
        onOpenChange={setEnterpriseBonusOpen}
        status={status}
        username={user?.username}
        amount={topupAmount}
      />
    </>
  );
}
