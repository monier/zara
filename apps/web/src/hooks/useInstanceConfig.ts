import { useEffect, useState } from "react";
import { getConfig, type InstanceConfig } from "../services/api/auth";

/** The public instance configuration, fetched fresh on every mount (null while loading or on error). */
export function useInstanceConfig(): InstanceConfig | null {
  const [config, setConfig] = useState<InstanceConfig | null>(null);
  useEffect(() => {
    let active = true;
    getConfig()
      .then((value) => {
        if (active) setConfig(value);
      })
      .catch(() => {
        if (active) setConfig(null);
      });
    return () => {
      active = false;
    };
  }, []);
  return config;
}
