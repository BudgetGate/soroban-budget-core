#![no_std]
use soroban_sdk::{contract, contractimpl, symbol_short, Env, Address, Bytes};

#[contract]
pub struct StorageContract;

#[contractimpl]
impl StorageContract {
    pub fn run(env: Env, target: Address) {
        env.storage().instance().set(&symbol_short!("INST"), &10u32);
        env.storage().temporary().set(&symbol_short!("TEMP"), &20u32);
        env.storage().persistent().set(&symbol_short!("PERS"), &30u32);
        env.events().publish((symbol_short!("evt"),), 40u32);
        let mut data = Bytes::from_array(&env, &[1, 2, 3]);
        for _ in 0..3 {
            data = env.crypto().sha256(&data).into();
        }
        let _: u32 = env.invoke_contract(&target, &symbol_short!("ping"), soroban_sdk::vec![&env]);
    }
}
